import { createContext, useContext } from "react";

import type { PlayerProblemReportContext } from "../types";

/**
 * Opens the pipeline file report for what is playing. Without one the player
 * offers no "Report this file".
 */
export const PlayerIssueReportContext = createContext<
  ((context: PlayerProblemReportContext) => void) | undefined
>(undefined);

export function usePlayerIssueReport():
  | ((context: PlayerProblemReportContext) => void)
  | undefined {
  return useContext(PlayerIssueReportContext);
}
