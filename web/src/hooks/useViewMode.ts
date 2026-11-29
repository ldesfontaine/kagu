import { useCallback, useState } from "react";

import { listViews, readViewMode, writeViewMode, type ViewMode } from "../lib/viewMode";

const browserStorage = () => window.localStorage;

// Le mode d'affichage d'une liste (tuiles, tableau, carte), relu au montage et
// gardé à chaque bascule. `list` nomme la liste : chacune garde le sien.
export function useViewMode(list: string, fallback: ViewMode, offered: readonly ViewMode[] = listViews): [ViewMode, (mode: ViewMode) => void] {
  const [mode, setMode] = useState<ViewMode>(() => readViewMode(browserStorage, list, fallback, offered));
  const choose = useCallback(
    (next: ViewMode) => {
      setMode(next);
      writeViewMode(browserStorage, list, next);
    },
    [list],
  );
  return [mode, choose];
}
