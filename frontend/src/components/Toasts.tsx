import { createContext, useCallback, useContext, useState, type ReactNode } from "react";

type Level = "info" | "error" | "success";
interface Toast {
  id: number;
  level: Level;
  text: string;
}

const ToastContext = createContext<(text: string, level?: Level) => void>(() => {});

/** Returns a function that shows a short message in the corner. */
export const useToast = () => useContext(ToastContext);

let nextId = 1;

export function ToastProvider({ children }: { children: ReactNode }) {
  const [toasts, setToasts] = useState<Toast[]>([]);

  const push = useCallback((text: string, level: Level = "info") => {
    const id = nextId++;
    setToasts((t) => [...t.slice(-3), { id, level, text }]);
    window.setTimeout(() => setToasts((t) => t.filter((x) => x.id !== id)), level === "error" ? 6000 : 3500);
  }, []);

  return (
    <ToastContext.Provider value={push}>
      {children}
      <div className="toasts" role="status" aria-live="polite">
        {toasts.map((t) => (
          <div key={t.id} className={`toast toast-${t.level}`} onClick={() => setToasts((all) => all.filter((x) => x.id !== t.id))}>
            {t.text}
          </div>
        ))}
      </div>
    </ToastContext.Provider>
  );
}
