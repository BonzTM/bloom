import {
  useEffect,
  useId,
  useLayoutEffect,
  useRef,
  useState,
  type ReactNode,
  type RefObject,
} from "react";
import {
  isRouteErrorResponse,
  Link,
  Outlet,
  ScrollRestoration,
  useLocation,
  useRouteError,
} from "react-router-dom";
import { PermissionGate } from "../features/auth/components/permission-gate.js";
import { SessionControls } from "../features/auth/components/session-controls.js";
import { useSession } from "../features/auth/hooks/auth-queries.js";
import { permissions } from "../features/auth/permissions.js";
import { GlobalSearch } from "../features/requests/components/global-search.js";
import { useModulesOn } from "../features/modules/hooks/modules-queries.js";
import { VersionBadge } from "../features/system/components/version-badge.js";
import { NavIcon, type IconName } from "./nav-icons.js";
import {
  groupFor,
  isHomeArea,
  NAV_GROUPS,
  normalizePath,
  pageFor,
  visiblePages,
  type NavPage,
} from "./nav-model.js";
import { RouteErrorBoundary } from "./route-error-boundary.js";
import { useFocusRescue } from "../lib/react/use-focus-rescue.js";
import { useRouteFocus } from "./use-route-focus.js";

// The app shell: a sidebar with the brand and one short list of areas, a
// top bar with search and the account menu, and the page. An area with
// several pages shows them as tabs above the page. On narrow screens the
// sidebar becomes a drawer opened from the top bar; there is one navigation
// and one set of names either way.
export function AppLayout(): ReactNode {
  const main = useRef<HTMLElement>(null);
  const bar = useRef<HTMLElement>(null);
  const sidebar = useRef<HTMLElement>(null);
  const toggle = useRef<HTMLButtonElement>(null);
  const [open, setOpen] = useState(false);
  const location = useLocation();
  const navId = useId();
  useRouteFocus(main);
  useFocusRescue(main);
  useBarHeight(bar);
  useCloseOnNavigate(location.pathname, setOpen);
  useDrawerFocus(open, setOpen, sidebar, toggle);
  const closeDrawer = (): void => {
    setOpen(false);
    toggle.current?.focus();
  };
  return (
    <div className={open ? "shell nav-open" : "shell"}>
      {/* A new page starts at the top; going back returns to the position. */}
      <ScrollRestoration />
      {open ? (
        <button
          type="button"
          className="nav-backdrop"
          aria-label="Dismiss navigation"
          tabIndex={-1}
          onClick={closeDrawer}
        />
      ) : null}
      <aside className="sidebar" id={navId} ref={sidebar}>
        <div className="sidebar-header">
          <Link to="/" className="brand">
            <span className="brand-mark" aria-hidden="true" />
            Bloom
          </Link>
          <button
            type="button"
            className="btn-ghost nav-close"
            aria-label="Close navigation"
            hidden={!open}
            onClick={closeDrawer}
          >
            <NavIcon name="close" />
          </button>
        </div>
        <Sidebar
          pathname={normalizePath(location.pathname)}
          onNavigate={() => {
            setOpen(false);
          }}
        />
        <div className="sidebar-footer">
          <VersionBadge quiet />
        </div>
      </aside>
      <div className="content">
        <header className="topbar" ref={bar}>
          <button
            ref={toggle}
            type="button"
            className="btn-ghost nav-toggle"
            aria-expanded={open}
            aria-controls={navId}
            onClick={() => {
              setOpen((current) => !current);
            }}
          >
            <NavIcon name="menu" />
            <span className="visually-hidden">Menu</span>
          </button>
          <PermissionGate anyOf={[permissions.requestsCreate]}>
            <GlobalSearch />
          </PermissionGate>
          <div className="topbar-session session-controls">
            <SessionControls />
          </div>
        </header>
        <main ref={main} tabIndex={-1}>
          <SectionTabs pathname={normalizePath(location.pathname)} />
          <RouteErrorBoundary>
            <Outlet />
          </RouteErrorBoundary>
        </main>
      </div>
    </div>
  );
}

// Home, each area the account may open, and About. An area is current when
// the page is any of its pages or beneath one, such as a title under
// Discover or a watch under Playback. Following a link closes the drawer
// even when it leads to the page already open.
function Sidebar({
  pathname,
  onNavigate,
}: Readonly<{ pathname: string; onNavigate: () => void }>): ReactNode {
  const session = useSession();
  const granted = session.data?.permissions ?? [];
  const modulesOn = useModulesOn();
  return (
    <nav aria-label="Main navigation">
      <ul>
        <SidebarLink
          to="/"
          icon="home"
          current={isHomeArea(pathname)}
          onNavigate={onNavigate}
        >
          Home
        </SidebarLink>
        {NAV_GROUPS.map((group) => {
          const first = visiblePages(group, granted, modulesOn)[0];
          return first === undefined ? null : (
            <SidebarLink
              key={group.label}
              to={first.to}
              icon={group.icon}
              current={pageFor(group, pathname) !== undefined}
              onNavigate={onNavigate}
            >
              {group.label}
            </SidebarLink>
          );
        })}
        <SidebarLink
          to="/about"
          icon="info"
          current={pathname === "/about"}
          onNavigate={onNavigate}
        >
          About
        </SidebarLink>
      </ul>
    </nav>
  );
}

type SidebarLinkProps = Readonly<{
  to: string;
  icon: IconName;
  current: boolean;
  onNavigate: () => void;
  children: ReactNode;
}>;

function SidebarLink({
  to,
  icon,
  current,
  onNavigate,
  children,
}: SidebarLinkProps): ReactNode {
  const { pathname } = useLocation();
  const exact = normalizePath(pathname) === to;
  return (
    <li>
      <Link
        to={to}
        className={current ? "active" : undefined}
        aria-current={sidebarCurrent(current, exact)}
        onClick={onNavigate}
      >
        <NavIcon name={icon} />
        <span>{children}</span>
      </Link>
    </li>
  );
}

// The link of the open page is the current page; an area's link while one
// of its other pages is open marks the current location instead.
function sidebarCurrent(
  current: boolean,
  exact: boolean,
): "page" | "location" | undefined {
  if (!current) {
    return undefined;
  }
  return exact ? "page" : "location";
}

// The pages of the current area as tabs, shown only when the account may
// open more than one of them. The tab of the open page is marked current;
// a page beneath it, such as one watch, marks its tab as the location.
function SectionTabs({ pathname }: Readonly<{ pathname: string }>): ReactNode {
  const session = useSession();
  const modulesOn = useModulesOn();
  const tabs = useRef<HTMLElement>(null);
  // On a phone the open page's tab may be past the edge of the strip, also when a
  // module adds a tab before it.
  useEffect(() => {
    const strip = tabs.current;
    const active = strip?.querySelector<HTMLElement>("a.active");
    if (strip !== null && active != null) {
      strip.scrollLeft =
        active.offsetLeft - (strip.clientWidth - active.offsetWidth) / 2;
    }
  }, [pathname, modulesOn.length]);
  const group = groupFor(pathname);
  if (
    group === undefined ||
    session.data === undefined ||
    session.data === null
  ) {
    return null;
  }
  const pages = visiblePages(group, session.data.permissions, modulesOn);
  if (pages.length < 2) {
    return null;
  }
  const current = pageFor(group, pathname);
  return (
    <nav
      ref={tabs}
      className="section-tabs"
      aria-label={`${group.label} pages`}
    >
      <ul>
        {pages.map((page) => (
          <li key={page.to}>
            <Link
              to={page.to}
              className={page === current ? "active" : undefined}
              aria-current={tabCurrent(page, current, pathname)}
            >
              {page.label}
            </Link>
          </li>
        ))}
      </ul>
    </nav>
  );
}

function tabCurrent(
  page: NavPage,
  current: NavPage | undefined,
  pathname: string,
): "page" | "location" | undefined {
  if (page !== current) {
    return undefined;
  }
  return pathname === page.to ? "page" : "location";
}

// On narrow screens the drawer opens from a button that follows it in the
// page, so opening it moves focus to its first link; Escape closes it and
// returns focus to the button.
function useDrawerFocus(
  open: boolean,
  setOpen: (open: boolean) => void,
  sidebar: RefObject<HTMLElement | null>,
  toggle: RefObject<HTMLButtonElement | null>,
): void {
  useEffect(() => {
    if (!open) {
      return undefined;
    }
    sidebar.current?.querySelector<HTMLElement>("nav a[href]")?.focus();
    function onKey(event: KeyboardEvent): void {
      if (event.key === "Escape") {
        setOpen(false);
        toggle.current?.focus();
      }
    }
    document.addEventListener("keydown", onKey);
    return () => {
      document.removeEventListener("keydown", onKey);
    };
  }, [open, setOpen, sidebar, toggle]);
}

function useCloseOnNavigate(
  pathname: string,
  setOpen: (open: boolean) => void,
): void {
  const previous = useRef(pathname);
  useLayoutEffect(() => {
    if (previous.current !== pathname) {
      previous.current = pathname;
      setOpen(false);
    }
  }, [pathname, setOpen]);
}

// The top bar is sticky and its height depends on how its controls wrap, so
// the measured height is written to a custom property that scroll padding
// reads: focus and anchors then always land below it.
function useBarHeight(bar: RefObject<HTMLElement | null>): void {
  useLayoutEffect(() => {
    const element = bar.current;
    if (element === null || typeof ResizeObserver === "undefined") {
      return undefined;
    }
    const root = document.documentElement;
    const apply = (): void => {
      root.style.setProperty(
        "--bar-height",
        `${String(Math.ceil(element.getBoundingClientRect().height))}px`,
      );
    };
    apply();
    const observer = new ResizeObserver(apply);
    observer.observe(element);
    return () => {
      observer.disconnect();
      root.style.removeProperty("--bar-height");
    };
  }, [bar]);
}

export function RouterErrorPage(): ReactNode {
  const error: unknown = useRouteError();
  const notFound = isNotFoundError(error);
  return (
    <main>
      <h1>{notFound ? "Page not found" : "Something went wrong"}</h1>
      <p role="alert">
        {notFound
          ? "The requested page does not exist."
          : "The page could not be loaded."}
      </p>
      <p>
        <Link to="/">Return to home</Link>
      </p>
    </main>
  );
}

function isNotFoundError(error: unknown): boolean {
  return isRouteErrorResponse(error) && error.status === 404;
}
