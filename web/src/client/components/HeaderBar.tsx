import type { ConnectionStatus } from '../../shared/types';

interface HeaderBarProps {
  domain: string;
  connection: ConnectionStatus;
  retryAttempt: number;
  username: string;
  onOpenRequestDrawer: () => void;
  onLogout: () => void;
}

export function HeaderBar({
  domain,
  connection,
  retryAttempt,
  username,
  onOpenRequestDrawer,
  onLogout,
}: HeaderBarProps) {
  const statusLabel =
    connection === 'online'
      ? 'Host Online'
      : connection === 'connecting'
        ? 'Connecting...'
        : retryAttempt > 0
          ? `Host Offline (retry #${retryAttempt})`
          : 'Host Offline';

  return (
    <header className="hs-header">
      <div className="hs-header-inner">
        <div className="hs-brand-group">
          <div className="hs-brand-title">
            <span className="hs-logo-dot" aria-hidden="true" />
            <h1 className="hs-domain">{domain}</h1>
          </div>
          <span
            className={`hs-status-pill hs-status-${connection}`}
            role="status"
            aria-live="polite"
          >
            <span className="hs-status-indicator" aria-hidden="true" />
            {statusLabel}
          </span>
        </div>

        <div className="hs-header-actions">
          <span
            className="hs-btn hs-btn-ghost hs-user-chip"
            title="Authenticated session username"
          >
            <span className="hs-user-label">User:</span>
            <strong>{username}</strong>
          </span>

          <button
            type="button"
            className="hs-btn hs-btn-primary"
            onClick={onOpenRequestDrawer}
          >
            Request a File
          </button>

          <button
            type="button"
            className="hs-btn hs-btn-ghost hs-btn-sm"
            onClick={onLogout}
          >
            Sign Out
          </button>
        </div>
      </div>
    </header>
  );
}
