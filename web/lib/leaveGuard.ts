"use client";

import { createContext, useContext } from "react";

type LeaveGuard = {
  hasChanges: () => boolean;
  guard: (navigate: () => void) => void;
  guardExit: (navigate: () => void, prepare?: () => Promise<boolean>) => void;
};

// The public pages do not mount the console form registry.
export const LeaveContext = createContext<LeaveGuard>({
  hasChanges: () => false,
  guard: navigate => navigate(),
  guardExit: async (navigate, prepare) => { if (!prepare || await prepare()) navigate(); },
});

export function useLeaveGuard() {
  return useContext(LeaveContext);
}
