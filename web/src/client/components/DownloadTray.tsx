import { EvaProgress, type EvaGaugeTone } from '@/components/evangelion/progress';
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

function progressToneForTask(status: DownloadTask['status']): EvaGaugeTone {
  switch (status) {
    case 'completed':
    case 'ready_to_save':
      return 'mint';
    case 'paused_offline':
    case 'paused_auth':
    case 'mutated':
    case 'error':
      return 'red';
    case 'paused_user':
      return 'grey';
    default:
      return 'amber';
  }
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
      <div className="hs-download-tray-inner">
        {(connection === 'offline' || hasPausedOffline) && (
          <div className="eu-alert" data-variant="emergency" role="alert">
            <div className="eu-alert-hazard" aria-hidden="true" />
            <div className="eu-alert-body">
              <div className="eu-alert-head">
                <span className="eu-alert-jp" aria-hidden="true">
                  通信遮断
                </span>
                <span className="eu-alert-title">HOST OFFLINE — DOWNLOAD PAUSED</span>
              </div>
              <p className="eu-alert-desc">
                Waiting for Host to come back online. Resumable transfers will continue
                automatically from their last saved byte offset.
              </p>
            </div>
          </div>
        )}

        {hasPausedAuth && (
          <div className="eu-alert" role="status">
            <div className="eu-alert-rail" aria-hidden="true" />
            <div className="eu-alert-body">
              <div className="eu-alert-head">
                <span className="eu-alert-jp" aria-hidden="true">
                  再認証要
                </span>
                <span className="eu-alert-title">SIGN-IN REQUIRED — DOWNLOAD PROGRESS SAVED</span>
              </div>
              <p className="eu-alert-desc">
                Re-authenticate to resume your transfer automatically from its saved byte offset.
              </p>
            </div>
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
                  ? 'DIRECT DISK'
                  : task.tier === 'opfs'
                    ? 'OPFS RESUMABLE'
                    : 'BROWSER DOWNLOAD';

              return (
                <li key={task.id} className={`hs-download-item hs-dl-${task.status}`}>
                  <div className="hs-download-top">
                    <div className="hs-download-info">
                      <span className="hs-download-name" title={task.file.name}>
                        {task.file.name}
                      </span>
                      <span className="hs-download-meta">
                        {formatBytes(task.bytesReceived)} / {formatBytes(task.totalBytes)} ({pct}%)
                        {' · '}
                        {tierLabel}
                      </span>
                    </div>

                    <div className="hs-download-actions">
                      {task.status === 'downloading' && (
                        <button
                          type="button"
                          className="eu-btn hs-btn-sm"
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
                          className="eu-btn hs-btn-sm"
                          data-variant="primary"
                          disabled={connection === 'offline'}
                          onClick={() => onResume(task.id)}
                        >
                          {task.tier === 'native' ? 'Retry' : 'Resume'}
                        </button>
                      )}
                      {task.status === 'ready_to_save' && (
                        <button
                          type="button"
                          className="eu-btn hs-btn-sm"
                          data-variant="primary"
                          onClick={() => onSaveReady(task.id)}
                        >
                          Ready — Save File
                        </button>
                      )}
                      {task.status === 'mutated' && (
                        <button
                          type="button"
                          className="eu-btn hs-btn-sm"
                          data-variant="primary"
                          onClick={() => onRestart(task.id)}
                        >
                          Restart
                        </button>
                      )}
                      <button
                        type="button"
                        className="eu-btn hs-btn-sm"
                        onClick={() => onCancel(task.id)}
                      >
                        {task.status === 'completed' ? 'Dismiss' : 'Cancel'}
                      </button>
                    </div>
                  </div>

                  <EvaProgress
                    value={task.status === 'starting' && pct === 0 ? null : pct}
                    indeterminate={task.status === 'starting' && pct === 0}
                    tone={progressToneForTask(task.status)}
                    size="sm"
                    aria-label={`Download progress for ${task.file.name}`}
                  />

                  {(task.notice || task.errorMessage) && (
                    <p
                      className={`hs-download-note ${task.errorMessage ? 'hs-download-note-err' : ''}`}
                    >
                      {task.errorMessage ?? task.notice}
                    </p>
                  )}
                </li>
              );
            })}
          </ul>
        )}
      </div>
    </aside>
  );
}
