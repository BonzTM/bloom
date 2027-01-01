import {
  useInfiniteQuery,
  useMutation,
  useQuery,
  useQueryClient,
} from "@tanstack/react-query";
import type { ReportsApi } from "../api/reports-api.js";
import type {
  CreateReportInput,
  ProblemReportDetail,
  ProblemReportsPage,
} from "../api/reports-schemas.js";
import { useReportsApi } from "../reports-context.js";

// Who reads, and whether they handle the reports of others.
export type ReportReader = Readonly<{ accountId: string; handles: boolean }>;

// Keys carry the account and its permission, because both decide which reports
// the server answers with. Nothing read under another one is served again.
const reportsKeys = {
  all: (accountId: string) => ["reports", accountId] as const,
  list: (reader: ReportReader, state: "open" | "all") =>
    [
      ...reportsKeys.all(reader.accountId),
      "list",
      reader.handles,
      state,
    ] as const,
  lists: (accountId: string) =>
    [...reportsKeys.all(accountId), "list"] as const,
  report: (reader: ReportReader, id: string) =>
    [
      ...reportsKeys.all(reader.accountId),
      "report",
      reader.handles,
      id,
    ] as const,
};

const firstPage: string | undefined = undefined;

export function useReports(reader: ReportReader, state: "open" | "all") {
  const api = useReportsApi();
  return useInfiniteQuery({
    queryKey: reportsKeys.list(reader, state),
    queryFn: ({ pageParam, signal }) => api.list(state, pageParam, signal),
    initialPageParam: firstPage,
    getNextPageParam: (page: ProblemReportsPage) =>
      page.next_cursor === "" ? undefined : page.next_cursor,
    meta: { sessionScoped: true },
  });
}

export function useReport(reader: ReportReader, id: string) {
  const api = useReportsApi();
  return useQuery({
    queryKey: reportsKeys.report(reader, id),
    queryFn: ({ signal }) => api.get(id, signal),
    meta: { sessionScoped: true },
  });
}

export function useCreateReport(accountId: string) {
  const api = useReportsApi();
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (input: CreateReportInput) => api.create(input),
    onSuccess: () =>
      queryClient.invalidateQueries({ queryKey: reportsKeys.lists(accountId) }),
  });
}

// A comment or a change of state. The server answers with the whole report.
export function useReportChange(reader: ReportReader, id: string) {
  const api = useReportsApi();
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (change: (api: ReportsApi) => Promise<ProblemReportDetail>) =>
      change(api),
    onSuccess: async (report) => {
      queryClient.setQueryData(reportsKeys.report(reader, id), report);
      await queryClient.invalidateQueries({
        queryKey: reportsKeys.lists(reader.accountId),
      });
    },
  });
}
