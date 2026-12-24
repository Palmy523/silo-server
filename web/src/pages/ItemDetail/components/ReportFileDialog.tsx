import { useState } from "react";

import { fetchWithSession } from "@/api/client";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Label } from "@/components/ui/label";
import { Textarea } from "@/components/ui/textarea";

export type FileReportKind = "movie" | "subtitle";

export interface FileReport {
  kind: FileReportKind;
  reason: string;
  note: string;
}

const MOVIE_REASONS = [
  { id: "wont_play", label: "Won't play or looks corrupt" },
  { id: "burned_in", label: "Foreign subtitles are burned in" },
  { id: "telesync", label: "Telesync or cam" },
  { id: "other", label: "Something else" },
];

const SUBTITLE_REASONS = [
  { id: "timing", label: "Misaligned" },
  { id: "wrong_language", label: "Wrong language" },
  { id: "wrong_script", label: "Incorrect script" },
  { id: "other", label: "Something else" },
];

/** Sends a movie or episode file report to the home pipeline. */
export async function submitPipelineFileReport(
  target: { movieTmdbId: string } | { episodeContentId: string },
  report: FileReport,
): Promise<void> {
  const path = report.kind === "subtitle" ? "subtitle-report" : "bad-title";
  const url =
    "movieTmdbId" in target
      ? `/api/v1/pipeline/movies/${encodeURIComponent(target.movieTmdbId)}/${path}`
      : `/api/v1/pipeline/episodes/${encodeURIComponent(target.episodeContentId)}/${path}`;
  const session = await fetchWithSession(url, {
    method: "POST",
    headers: { "Content-Type": "application/json", Accept: "application/json" },
    body: JSON.stringify({
      source: "desktop",
      kind: report.kind,
      reason: report.reason,
      note: report.note,
    }),
  });
  const body = (await session.res.json().catch(() => ({}))) as { error?: string };
  if (!session.res.ok) {
    throw new Error(body.error || "Could not send the report.");
  }
}

export function ReportFileDialog({
  open,
  onOpenChange,
  onSubmit,
  videoLabel = "The movie",
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onSubmit: (report: FileReport) => Promise<void>;
  /** First choice label. Episodes say "The episode". */
  videoLabel?: string;
}) {
  const [kind, setKind] = useState<FileReportKind | "">("");
  const [reason, setReason] = useState("");
  const [note, setNote] = useState("");
  const [error, setError] = useState("");
  const [pending, setPending] = useState(false);

  const reasons = kind === "subtitle" ? SUBTITLE_REASONS : MOVIE_REASONS;
  const needsNote = reason === "other";

  const reset = () => {
    setKind("");
    setReason("");
    setNote("");
    setError("");
    setPending(false);
  };

  const close = (next: boolean) => {
    if (!next) reset();
    onOpenChange(next);
  };

  const submit = async () => {
    if (kind !== "movie" && kind !== "subtitle") {
      setError("Choose the movie or the subtitles.");
      return;
    }
    if (!reason) {
      setError("Choose a reason.");
      return;
    }
    if (needsNote && note.trim() === "") {
      setError("Add a short note.");
      return;
    }
    setPending(true);
    setError("");
    try {
      await onSubmit({ kind, reason, note: note.trim() });
      close(false);
    } catch (err) {
      setError(err instanceof Error ? err.message : "Could not send the report.");
      setPending(false);
    }
  };

  return (
    <Dialog open={open} onOpenChange={close}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>Report this file</DialogTitle>
          <DialogDescription>
            {kind === ""
              ? `Is the problem ${videoLabel.toLowerCase()}, or the subtitles?`
              : "What is wrong? A person reviews this before anything is replaced."}
          </DialogDescription>
        </DialogHeader>
        {kind === "" ? (
          <div className="flex flex-col gap-2">
            <Button type="button" variant="secondary" onClick={() => setKind("movie")}>
              {videoLabel}
            </Button>
            <Button type="button" variant="secondary" onClick={() => setKind("subtitle")}>
              The subtitles
            </Button>
          </div>
        ) : (
          <div className="flex flex-col gap-3">
            {reasons.map((row) => (
              <label key={row.id} className="flex items-center gap-2 text-sm">
                <input
                  type="radio"
                  name="file-report-reason"
                  value={row.id}
                  checked={reason === row.id}
                  onChange={() => setReason(row.id)}
                />
                {row.label}
              </label>
            ))}
            {needsNote ? (
              <div className="flex flex-col gap-1">
                <Label htmlFor="file-report-note">Note</Label>
                <Textarea
                  id="file-report-note"
                  value={note}
                  maxLength={500}
                  onChange={(event) => setNote(event.target.value)}
                />
              </div>
            ) : null}
          </div>
        )}
        {error ? <p className="text-destructive text-sm">{error}</p> : null}
        <DialogFooter>
          {kind !== "" ? (
            <Button
              type="button"
              variant="ghost"
              disabled={pending}
              onClick={() => {
                setReason("");
                setKind("");
              }}
            >
              Back
            </Button>
          ) : null}
          <Button type="button" variant="secondary" disabled={pending} onClick={() => close(false)}>
            Cancel
          </Button>
          {kind !== "" ? (
            <Button type="button" disabled={pending} onClick={() => void submit()}>
              {pending ? "Sending…" : "Send report"}
            </Button>
          ) : null}
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
