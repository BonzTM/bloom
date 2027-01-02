import type {
  DeliveryEventType,
  NotificationKind,
} from "../api/notification-schemas.js";

const KIND_LABELS: Readonly<Record<NotificationKind, string>> = {
  webhook: "Webhook",
  discord: "Discord",
  email: "Email",
};

const EVENT_LABELS: Readonly<Record<DeliveryEventType, string>> = {
  created: "Request created",
  approved: "Request approved",
  declined: "Request declined",
  dispatched: "Sent to the download manager",
  available: "Available to watch",
  failed: "Fulfilment failed",
  "playback.session_started": "Playback started",
  "problem.reported": "Problem reported",
  "problem.resolved": "Problem resolved",
  "alert.opened": "Alert opened",
  "alert.ended": "Alert ended",
};

export function kindLabel(kind: NotificationKind): string {
  return KIND_LABELS[kind];
}

export function eventLabel(event: DeliveryEventType): string {
  return EVENT_LABELS[event];
}

const STATUS_BADGES = {
  pending: "badge badge-warning",
  sent: "badge badge-success",
  failed: "badge badge-danger",
} as const;

export function deliveryBadgeClass(status: keyof typeof STATUS_BADGES): string {
  return STATUS_BADGES[status];
}
