export function personPath(serverId: string, personId: string): string {
  return `/admin/people/${encodeURIComponent(serverId)}/${encodeURIComponent(personId)}`;
}
