import { useCallback, useEffect, useRef, type RefObject } from 'react'
import { useFilesActions, useFilesDirectory, useFilesSplit, useFilesUi } from '../context'
import { findByPrefix } from '../lib/selection'

/** Number of visible columns in grid view, measured from the first row. */
function gridColumnCount(container: HTMLElement | null): number {
  const rows = container?.querySelectorAll('[data-file-entry]')
  if (!rows?.length) return 1
  const top = rows[0].getBoundingClientRect().top
  let count = 0
  rows.forEach((row) => {
    if (row.getBoundingClientRect().top === top) count++
  })
  return Math.max(1, count)
}

/** Rows in one page (times grid columns) for PageUp/PageDown, measured from the DOM. */
function pageStep(container: HTMLElement | null, viewMode: string): number {
  const rows = container?.querySelectorAll('[data-file-entry]')
  if (!container || !rows?.length) return 10
  const cols = viewMode === 'grid' ? gridColumnCount(container) : 1
  const firstTop = rows[0].getBoundingClientRect().top
  const belowTop = rows[cols]?.getBoundingClientRect().top
  const rowHeight = belowTop !== undefined && belowTop > firstTop ? belowTop - firstTop : 44
  const visibleRows = Math.max(1, Math.floor(container.clientHeight / Math.max(1, rowHeight)))
  return Math.max(1, visibleRows * cols)
}

/**
 * Keyboard handling for one pane, listened for on the pane's own container
 * instead of the window, so keys never act on both panes at once. Only the
 * active pane handles keys while the split view is open.
 */
export function useFilesKeyboard(containerRef: RefObject<HTMLElement | null>) {
  const { sortedAndFilteredEntries: entries, paneId, deviceId, viewMode } = useFilesDirectory()
  const { focusedIndex, isDialogOpen, selectedPaths } = useFilesUi()
  const split = useFilesSplit()
  const {
    setFocusedIndex,
    handleEntrySelect,
    goUp,
    setDeleteDialog,
    setBulkDeleteDialog,
    handleRenameEntry,
    handleSelectAll,
    copyItems,
    cutItems,
    pasteClipboard,
    closePreview,
    toggleSelection,
    clearSelection,
    selectRangeReplace,
    setShortcutsOpen,
  } = useFilesActions()

  // Type-ahead buffer: letters typed within 500 ms jump to the next match.
  const typeAhead = useRef({ buffer: '', lastAt: 0 })

  const isActivePane = !split?.splitOpen || split.activePane === paneId

  const handleKeyDown = useCallback(
    (e: KeyboardEvent) => {
      if (!isActivePane) return

      // Don't handle if typing in an input or textarea
      const target = e.target as HTMLElement
      if (target.tagName === 'INPUT' || target.tagName === 'TEXTAREA' || target.isContentEditable) {
        return
      }

      if (isDialogOpen) return

      // The preview owns Escape while it is full screen.
      if (e.key === 'Escape' && document.querySelector('[data-files-fullscreen]')) return

      // Split view: Tab makes the other pane active, F5 copies and F6 moves
      // the selection (or cursor row) to the other pane. These run before
      // the button guard below, which would otherwise leave them to the
      // browser (focus movement, reload).
      if (split?.splitOpen && (e.key === 'Tab' || e.key === 'F5' || e.key === 'F6')) {
        const other = split.getOtherPane(paneId)
        if (!other) return
        e.preventDefault()
        if (e.key === 'Tab') {
          split.switchPane()
          return
        }
        // Columns have no pane-level selection to copy or move; use the
        // clipboard there (rows handle their own Enter/Space).
        if (viewMode === 'columns') return
        const focusedEntry = entries[focusedIndex]
        const items = selectedPaths.size > 0 ? Array.from(selectedPaths) : focusedEntry ? [focusedEntry.path] : []
        if (items.length === 0) return
        // The destination paste asks this pane before a move (confirmMove);
        // selection and tabs are only cleared when the move reports back,
        // so a cancelled move keeps them.
        other.dropItems(items, other.currentPath, e.key === 'F5' ? 'copy' : 'move', deviceId, paneId)
        return
      }

      // Columns are click/touch driven (rows own Enter/Space); paste, the
      // shortcuts dialog and Alt+Up to the parent apply at pane level there.
      if (viewMode === 'columns') {
        if (e.key === 'v' && (e.ctrlKey || e.metaKey) && !e.altKey) {
          e.preventDefault()
          pasteClipboard()
        } else if (e.key === '?' && !e.ctrlKey && !e.metaKey && !e.altKey) {
          e.preventDefault()
          setShortcutsOpen(true)
        } else if (e.key === 'ArrowUp' && e.altKey) {
          e.preventDefault()
          goUp()
        }
        return
      }

      // Menus, buttons and links own their keys. File rows are divs with a
      // role, so they keep the list shortcuts while other controls do not.
      if (
        target.closest('button, a, select, [role="menuitem"], [role="option"], [contenteditable="true"]') &&
        !target.closest('[data-file-entry]')
      ) {
        return
      }
      // A file row owns Enter and Space itself (its React handler runs for
      // the focused row); the preview resize handle owns its arrow keys.
      if ((e.key === 'Enter' || e.key === ' ') && target.closest('[data-file-entry]')) return
      if (target.closest('[role="separator"]')) return

      // Paste works in an empty folder too.
      if (e.key === 'v' && (e.ctrlKey || e.metaKey) && !e.altKey) {
        e.preventDefault()
        pasteClipboard()
        return
      }

      // Alt+Up goes to the parent folder (Backspace does too, below).
      if (e.key === 'ArrowUp' && e.altKey) {
        e.preventDefault()
        goUp()
        return
      }

      if (e.key === '?' && !e.ctrlKey && !e.metaKey && !e.altKey) {
        e.preventDefault()
        setShortcutsOpen(true)
        return
      }

      if (entries.length === 0) return

      const focusedEntry = entries[focusedIndex]
      const allPaths = entries.map((entry) => entry.path)

      // Move the cursor, extending the selection from a fixed anchor when
      // Shift is held (so Shift+Arrows can shrink the selection back).
      const moveTo = (targetIndex: number) => {
        const clamped = Math.min(entries.length - 1, Math.max(0, targetIndex))
        if (e.shiftKey && focusedEntry) {
          selectRangeReplace(allPaths, entries[clamped].path, focusedEntry.path)
        }
        setFocusedIndex(clamped)
      }

      const handleTypeAhead = (key: string) => {
        e.preventDefault()
        const now = Date.now()
        const names = entries.map((entry) => entry.name)
        let buffer = now - typeAhead.current.lastAt < 500 ? typeAhead.current.buffer + key : key
        typeAhead.current.lastAt = now
        let index = findByPrefix(names, buffer, focusedIndex + 1)
        if (index < 0 && buffer.length > 1) {
          buffer = key
          index = findByPrefix(names, buffer, focusedIndex + 1)
        }
        typeAhead.current.buffer = buffer
        if (index >= 0) setFocusedIndex(index)
      }

      switch (e.key) {
        case 'ArrowUp': {
          e.preventDefault()
          if (focusedIndex > 0) {
            const step = viewMode === 'grid' ? gridColumnCount(containerRef.current) : 1
            moveTo(focusedIndex - step)
          }
          break
        }

        case 'ArrowDown': {
          e.preventDefault()
          if (focusedIndex < entries.length - 1) {
            const step = viewMode === 'grid' ? gridColumnCount(containerRef.current) : 1
            moveTo(focusedIndex + step)
          }
          break
        }

        case 'PageUp':
          e.preventDefault()
          moveTo(focusedIndex - pageStep(containerRef.current, viewMode))
          break

        case 'PageDown':
          e.preventDefault()
          moveTo(focusedIndex + pageStep(containerRef.current, viewMode))
          break

        case 'Enter':
          e.preventDefault()
          if (focusedEntry) {
            handleEntrySelect(focusedEntry)
          }
          break

        case 'Backspace':
          e.preventDefault()
          goUp()
          break

        case 'Delete':
          e.preventDefault()
          if (selectedPaths.size > 1) {
            setBulkDeleteDialog(true)
          } else if (selectedPaths.size === 1) {
            const selectedEntry = entries.find((entry) => selectedPaths.has(entry.path))
            if (selectedEntry) {
              setDeleteDialog(selectedEntry)
            }
          } else if (focusedEntry) {
            setDeleteDialog(focusedEntry)
          }
          break

        case 'F2':
          e.preventDefault()
          if (focusedEntry) {
            handleRenameEntry(focusedEntry)
          }
          break

        case ' ':
          e.preventDefault()
          if (focusedEntry) {
            toggleSelection(focusedEntry.path)
          }
          break

        case 'a':
          if (e.ctrlKey || e.metaKey) {
            e.preventDefault()
            handleSelectAll()
          } else if (!e.altKey) {
            handleTypeAhead('a')
          }
          break

        // Clipboard (cubone pattern): copy or cut the selection, or the
        // focused item when nothing is selected; paste into this folder.
        case 'c':
        case 'x':
          // Selected page text keeps the browser's own copy.
          if ((e.ctrlKey || e.metaKey) && !e.altKey && !window.getSelection()?.toString()) {
            const items = selectedPaths.size > 0 ? Array.from(selectedPaths) : focusedEntry ? [focusedEntry.path] : []
            if (items.length === 0) break
            e.preventDefault()
            if (e.key === 'c') copyItems(items)
            else cutItems(items)
          } else if (!e.ctrlKey && !e.metaKey && !e.altKey) {
            handleTypeAhead(e.key)
          }
          break

        case 'Escape':
          e.preventDefault()
          if (selectedPaths.size > 0) {
            clearSelection()
          } else {
            closePreview()
          }
          break

        case 'Home':
          e.preventDefault()
          moveTo(0)
          break

        case 'End':
          e.preventDefault()
          moveTo(entries.length - 1)
          break

        default:
          if (e.key.length === 1 && !e.ctrlKey && !e.metaKey && !e.altKey) {
            handleTypeAhead(e.key)
          }
          break
      }
    },
    [
      containerRef,
      isActivePane,
      split,
      paneId,
      deviceId,
      viewMode,
      entries,
      focusedIndex,
      setFocusedIndex,
      handleEntrySelect,
      goUp,
      setDeleteDialog,
      setBulkDeleteDialog,
      handleRenameEntry,
      handleSelectAll,
      copyItems,
      cutItems,
      pasteClipboard,
      closePreview,
      isDialogOpen,
      selectedPaths,
      toggleSelection,
      clearSelection,
      selectRangeReplace,
      setShortcutsOpen,
    ]
  )

  useEffect(() => {
    const container = containerRef.current
    if (!container) return
    container.addEventListener('keydown', handleKeyDown)
    return () => container.removeEventListener('keydown', handleKeyDown)
  }, [containerRef, handleKeyDown])
}
