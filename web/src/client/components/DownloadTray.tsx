import type { ConnectionStatus } from '../../shared/types';
import type { DownloadTask } from '../download/types';
import { formatBytes } from '../sorting';

interface DownloadTrayProps {
  tasks: readonly DownloadTask[];
  connection: ConnectionStatus;
  onPause: (id: string) => void;
  onResume: (id: string) => void;
  onSaveReady: (id: string) => void;
  onRestart: (id: string) => void;
  onCancel: (id: string) => void;
}

export function DownloadTray({
  tasks,
  connection,
  onPause,
  onResume,
  onSaveReady,
  onRestart,
  onCancel,
}: DownloadTrayProps) {
  const hasPausedOffline = tasks.some((t) => t.status === 'paused_offline');
  const hasPausedAuth = tasks.some((t) => t.status === 'paused_auth');

  if (tasks.length === 0 && connection !== 'offline') {
    return null;
  }

  return (
    <aside className="hs-download-tray" aria-label="Downloads">
      {(connection === 'offline' || hasPausedOffline) && (
        <div className="hs-offline-banner" role="alert">
          <strong>Host Offline — Download Paused</strong>
          <span>
            Waiting for Host to come back online. Resumable transfers will continue automatically
            from their last saved byte offset.
          </span>
        </div>
      )}

      {hasPausedAuth && (
        <div className="hs-auth-banner" role="status">
          <strong>Sign-in Required — Download Progress Saved</strong>
          <span>
            Re-authenticate to resume your transfer automatically from its saved byte offset.
          </span>
        </div>
      )}

      {tasks.length > 0 && (
        <ul className="hs-download-list">
          {tasks.map((task) => {
            const pct =
              task.totalBytes > 0
                ? Math.min(100, Math.round((task.bytesReceived / task.totalBytes) * 100))
                : task.status === 'completed' || task.status === 'ready_to_save'
                  ? 100
                  : 0;
            const tierLabel =
              task.tier === 'fsa'
                ? 'Direct Disk'
                : task.tier === 'opfs'
                  ? 'OPFS Resumable'
                  : 'Browser Download';

            return (
              <li key={task.id} className={`hs-download-item hs-dl-${task.status}`}>
                <div className="hs-download-top">
                  <div className="hs-download-info">
                    <span className="hs-download-name" title={task.file.name}>
                      {task.file.name}
                    </span>
                    <span className="hs-download-meta">
                      {formatBytes(task.bytesReceived)} / {formatBytes(task.totalBytes)} ({pct}%) ·{' '}
                      {tierLabel}
                    </span>
                  </div>

                  <div className="hs-download-actions">
                    {task.status === 'downloading' && (
                      <button
                        type="button"
                        className="hs-btn hs-btn-ghost hs-btn-sm"
                        onClick={() => onPause(task.id)}
                      >
                        Pause
                      </button>
                    )}
                    {(task.status === 'paused_user' ||
                      task.status === 'error' ||
                      (task.tier === 'native' &&
                        (task.status === 'paused_offline' || connection === 'offline'))) && (
                      <button
                        type="button"
                        className="hs-btn hs-btn-primary hs-btn-sm"
                        disabled={connection === 'offline'}
                        onClick={() => onResume(task.id)}
                      >
                        {task.tier === 'native' ? 'Retry' : 'Resume'}
                      </button>
                    )}
                    {task.status === 'ready_to_save' && (
                      <button
                        type="button"
                        className="hs-btn hs-btn-primary hs-btn-sm"
                        onClick={() => onSaveReady(task.id)}
                      >
                        Ready — Save File
                      </button>
                    )}
                    {task.status === 'mutated' && (
                      <button
                        type="button"
                        className="hs-btn hs-btn-primary hs-btn-sm"
                        onClick={() => onRestart(task.id)}
                      >
                        Restart
                      </button>
                    )}
                    <button
                      type="button"
                      className="hs-btn hs-btn-ghost hs-btn-sm"
                      onClick={() => onCancel(task.id)}
                    >
                      {task.status === 'completed' ? 'Dismiss' : 'Cancel'}
                    </button>
                  </div>
                </div>

                <div className="hs-progress-track" aria-hidden="true">
                  <div className="hs-progress-fill" style={{ width: `${pct}%` }} />
                </div>

                {(task.notice || task.errorMessage) && (
                  <p className="hs-download-note">{task.errorMessage ?? task.notice}</p>
                )}
              </li>
            );
          })}
        </ul>
      )}
    </aside>
  );
}
