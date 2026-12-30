import type { ReactNode } from "react";
import { Link } from "react-router-dom";
import { PermissionGate } from "../../auth/components/permission-gate.js";
import { permissions } from "../../auth/permissions.js";

// Leads to the account's own requests, for accounts that may read them.
export function MyRequestsLink(): ReactNode {
  return (
    <PermissionGate anyOf={[permissions.requestsReadOwn]}>
      <Link to="/my-requests">See your requests.</Link>
    </PermissionGate>
  );
}
