import { useInfiniteQuery } from "@tanstack/react-query";
import { errorMessage, unwrap } from "../api/client";
import { Button, Empty, ErrorNote, Loading, Rows, SectionTitle } from "../components/ui";
import { fmtDateTime } from "../lib/time";
import { vault, type LogEntry } from "./api";

const PAGE = 50;

export function Log() {
  const log = useInfiniteQuery({
    queryKey: ["log"],
    queryFn: ({ pageParam }) => unwrap(vault.GET("/api/v1/log", { params: { query: { limit: PAGE, ...(pageParam > 0 && { before: pageParam }) } } })),
    initialPageParam: 0,
    getNextPageParam: (last: LogEntry[]) => (last.length === PAGE ? last[last.length - 1]!.seq : undefined),
    refetchInterval: 15_000,
  });
  if (log.error && !log.data) return <ErrorNote>{errorMessage(log.error)}</ErrorNote>;
  if (!log.data) return <Loading />;
  const lines = log.data.pages.flat();
  return (
    <section>
      <SectionTitle>What happened</SectionTitle>
      {lines.length === 0 ? (
        <Empty title="Nothing yet" />
      ) : (
        <Rows>
          {lines.map((e) => (
            <div key={e.seq} className="py-2 text-sm">
              <p className="break-words">{e.summary}</p>
              <p className="text-xs text-muted">
                {fmtDateTime(e.at)}, {e.by}
              </p>
            </div>
          ))}
        </Rows>
      )}
      {log.hasNextPage && (
        <Button className="mt-4 min-h-11 w-full" disabled={log.isFetchingNextPage} onClick={() => void log.fetchNextPage()}>
          Show older
        </Button>
      )}
    </section>
  );
}
