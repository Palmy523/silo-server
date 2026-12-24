import { useState, type ReactNode } from "react";

import { ReportFileDialog, submitPipelineFileReport } from "@/pages/ItemDetail/components/ReportFileDialog";
import { PlayerIssueReportContext } from "@/player/context/PlayerIssueReportContext";

/**
 * "Report this file" from the player. Movies and episodes send the two-step
 * report to the home pipeline. Series and seasons are not playable here.
 */
export function WatchIssueReport({
  kind,
  contentId,
  tmdbId,
  children,
}: {
  kind?: "movie" | "episode";
  contentId: string;
  tmdbId?: string;
  children: ReactNode;
}) {
  const canReport = kind === "movie" || kind === "episode";
  const [open, setOpen] = useState(false);
  return (
    <PlayerIssueReportContext.Provider value={canReport ? () => setOpen(true) : undefined}>
      {children}
      {canReport ? (
        <ReportFileDialog
          open={open}
          onOpenChange={setOpen}
          videoLabel={kind === "episode" ? "The episode" : "The movie"}
          onSubmit={async (report) => {
            if (kind === "movie") {
              const id = (tmdbId || "").trim();
              if (!id) {
                throw new Error("This movie has no TMDB id, so the pipeline cannot flag it.");
              }
              await submitPipelineFileReport({ movieTmdbId: id }, report);
              return;
            }
            await submitPipelineFileReport({ episodeContentId: contentId }, report);
          }}
        />
      ) : null}
    </PlayerIssueReportContext.Provider>
  );
}
