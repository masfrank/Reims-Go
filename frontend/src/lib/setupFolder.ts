import { DataRootCheck } from '../types'

type DataRootSelectionSource = 'preset' | 'custom'

export interface DataRootSelection {
  path: string
  source: DataRootSelectionSource
  immediate: boolean
}

export interface DataRootCheckState {
  result: DataRootCheck
  source: DataRootSelectionSource
}

export const DATA_ROOT_CHECK_DEBOUNCE_MS = 180

/**
 * Returns the check result that should stay visible for the active selection.
 * Keeping the previous custom result while a debounced or in-flight check runs
 * avoids unmounting and remounting feedback lines on every keystroke.
 */
export function resolveVisibleDataRootCheck(
  selection: DataRootSelection,
  check: DataRootCheckState | null,
): DataRootCheck | null {
  if (!selection.path || !check) return null
  if (check.source !== selection.source) return null
  return check.result
}

export function shouldShowCustomFreeHint(
  selection: DataRootSelection,
  visibleCheck: DataRootCheck | null,
): visibleCheck is DataRootCheck {
  return selection.source === 'custom' && !!selection.path && !!visibleCheck && !visibleCheck.error
}
