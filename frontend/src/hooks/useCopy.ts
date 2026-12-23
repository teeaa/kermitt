import { useCallback, useRef, useState } from "react";
import { copyText } from "../utils/clipboard";

/**
 * Copies text and reports it only if it worked. `copiedItem` holds the id of the last copied item
 * (the text itself by default) for a moment, for a check mark on its button.
 */
export function useCopy(onToast?: (msg: string) => void) {
  const [copiedItem, setCopiedItem] = useState<string | null>(null);
  const onToastRef = useRef(onToast);
  onToastRef.current = onToast;

  const copy = useCallback(async (text: string, message = "", id = text) => {
    if (!(await copyText(text))) {
      onToastRef.current?.("Could not copy to the clipboard.");
      return false;
    }
    setCopiedItem(id);
    if (message) onToastRef.current?.(message);
    setTimeout(() => setCopiedItem(null), 1500);
    return true;
  }, []);

  return { copiedItem, copy };
}
