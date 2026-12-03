import type { FileOperation } from '@/shared/api'
import { create } from 'zustand'
import { mergeOperations, upsertOperation } from '../lib/file-ops'

/**
 * Cross-device file operations, fed by the `file_ops` WebSocket topic and
 * GET /api/file-ops. In memory only, like the master's own list.
 */
interface FileOpsState {
  operations: FileOperation[]
  upsert: (op: FileOperation) => void
  merge: (list: FileOperation[]) => void
  /** Whether the transfers panel is open. */
  panelOpen: boolean
  setPanelOpen: (open: boolean) => void
}

export const useFileOpsStore = create<FileOpsState>()((set) => ({
  operations: [],
  upsert: (op) => set((state) => ({ operations: upsertOperation(state.operations, op) })),
  merge: (list) => set((state) => ({ operations: mergeOperations(state.operations, list) })),
  panelOpen: false,
  setPanelOpen: (panelOpen) => set({ panelOpen }),
}))
