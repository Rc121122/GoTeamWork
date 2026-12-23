import type { SharedEntry, TransferState } from "../api/types";
import { Dots } from "./Loaders";

export function formatBytes(n: number): string {
  if (!n) return "0 B";
  const units = ["B", "KB", "MB", "GB", "TB"];
  let i = 0;
  while (n >= 1024 && i < units.length - 1) {
    n /= 1024;
    i++;
  }
  return `${n.toFixed(n >= 10 || i === 0 ? 0 : 1)} ${units[i]}`;
}

function timeOf(unix: number): string {
  return new Date(unix * 1000).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" });
}

interface Props {
  entry: SharedEntry;
  mine: boolean;
  upload?: TransferState;
  download?: TransferState;
  onCopy: () => void;
  onDownload: () => void;
  onCancel: () => void;
  onReveal: (path: string) => void;
  /** Set for your own items: take the item back. */
  onRemove?: () => void;
}

/** One shared item: text, image or files, with its actions. */
export default function EntryCard({ entry, mine, upload, download, onCopy, onDownload, onCancel, onReveal, onRemove }: Props) {
  return (
    <article className={`entry entry-${entry.kind}`}>
      <header className="entry-head">
        <span className={`kind-icon kind-${entry.kind}`} aria-hidden />
        <span className="entry-author">{mine ? "You" : entry.userName}</span>
        <span className="muted small">{timeOf(entry.time)}</span>
        {mine && onRemove && (
          <button className="entry-remove" onClick={onRemove} title="Take this back: nobody can paste it any more" aria-label="Remove">
            Remove
          </button>
        )}
      </header>
      {entry.kind === "text" && (
        <>
          <pre className="entry-text">{entry.body.text}</pre>
          <div className="entry-actions">
            <button className="secondary small" onClick={onCopy}>Copy</button>
          </div>
        </>
      )}
      {entry.kind === "image" && (
        <>
          <img className="entry-image" src={`data:image/png;base64,${entry.body.png}`} alt={`Image ${entry.body.width}×${entry.body.height}`} />
          <div className="entry-actions">
            <span className="muted small">{entry.body.width}×{entry.body.height}</span>
            <button className="secondary small" onClick={onCopy}>Copy</button>
          </div>
        </>
      )}
      {entry.kind === "files" && <FilesBody entry={entry} mine={mine} upload={upload} download={download} onDownload={onDownload} onCancel={onCancel} onReveal={onReveal} />}
    </article>
  );
}

function Progress({ t }: { t: TransferState }) {
  const pct = t.total > 0 ? Math.min(100, Math.round((t.done / t.total) * 100)) : 0;
  return (
    <div className="progress" role="progressbar" aria-valuenow={pct} aria-valuemin={0} aria-valuemax={100}>
      <div className={`progress-track ${t.total > 0 ? "" : "indeterminate"}`}>
        <div className="progress-fill" style={t.total > 0 ? { width: `${pct}%` } : undefined} />
      </div>
      <span className="muted small">{t.total > 0 ? `${pct}% · ${formatBytes(t.done)} of ${formatBytes(t.total)}` : formatBytes(t.done)}</span>
    </div>
  );
}

function FilesBody({ entry, mine, upload, download, onDownload, onCancel, onReveal }: Omit<Props, "onCopy" | "entry" | "onRemove"> & { entry: Extract<SharedEntry, { kind: "files" }> }) {
  const b = entry.body;
  const shown = b.entries.slice(0, 5);
  const saved = download?.state === "done" ? download.paths ?? [] : [];
  return (
    <>
      <ul className="file-list">
        {shown.map((f) => (
          <li key={f.name}>
            <span className={f.dir ? "icon-folder" : "icon-file"} aria-hidden />
            <span className="file-name">{f.dir ? `${f.name}/` : f.name}</span>
            <span className="muted small">{formatBytes(f.size)}</span>
          </li>
        ))}
        {b.entries.length > shown.length && <li className="muted small">and {b.entries.length - shown.length} more</li>}
      </ul>
      <div className="entry-actions">
        {b.status === "failed" && <span className="error-text small">{b.error || "Sharing failed"}</span>}
        {b.status === "pending" && (
          mine ? (
            upload?.state === "running" ? (
              <>
                <Progress t={upload} />
                <button className="ghost small" onClick={onCancel}>Cancel</button>
              </>
            ) : (
              <span className="muted small ld-busy"><Dots size={4} />Getting ready to send</span>
            )
          ) : download?.state === "running" ? (
            <>
              <Progress t={download} />
              <button className="ghost small" onClick={onCancel}>Cancel</button>
            </>
          ) : (
            <>
              <span className="muted small ld-busy"><Dots size={4} />{entry.userName} is sending {formatBytes(b.totalSize)}</span>
              {download?.state === "failed" && <span className="error-text small">{download.error}</span>}
              <button className="primary small" onClick={onDownload} title="Starts receiving while it is still being sent">
                Download now
              </button>
            </>
          )
        )}
        {b.status === "ready" && (
          download?.state === "running" ? (
            <>
              <Progress t={download} />
              <button className="ghost small" onClick={onCancel}>Cancel</button>
            </>
          ) : saved.length > 0 ? (
            <>
              <span className="muted small">Saved</span>
              <button className="secondary small" onClick={() => onReveal(saved[0])}>Show in folder</button>
            </>
          ) : (
            <>
              <span className="muted small">
                {formatBytes(b.totalSize)}
                {b.storedSize && b.storedSize < b.totalSize ? ` · sent as ${formatBytes(b.storedSize)}` : ""}
              </span>
              {download?.state === "failed" && <span className="error-text small">{download.error}</span>}
              <button className="primary small" onClick={onDownload}>Download</button>
            </>
          )
        )}
      </div>
    </>
  );
}
