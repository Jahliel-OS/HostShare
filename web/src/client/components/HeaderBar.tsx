import { SegmentedControl, SegmentedControlItem } from '@ui-sdk/react/segmented-control';
import { EVA_THEMES, type EvaTheme } from '@/components/evangelion/theme';
import type { ConnectionStatus } from '../../shared/types';

interface HeaderBarProps {
  domain: string;
  connection: ConnectionStatus;
  retryAttempt: number;
  username: string;
  theme: EvaTheme;
  onThemeChange: (next: EvaTheme) => void;
  onOpenRequestDrawer: () => void;
  onLogout: () => void;
}

export function HeaderBar({
  domain,
  connection,
  retryAttempt,
  username,
  theme,
  onThemeChange,
  onOpenRequestDrawer,
  onLogout,
}: HeaderBarProps) {
  const statusLabel =
    connection === 'online'
      ? 'ONLINE'
      : connection === 'connecting'
        ? 'CONNECTING...'
        : retryAttempt > 0
          ? `OFFLINE — PAUSED (#${retryAttempt})`
          : 'OFFLINE — PAUSED';

  const statusVariant =
    connection === 'online' ? 'mint' : connection === 'offline' ? 'red-plate' : undefined;

  return (
    <header className="hs-header">
      <div className="hs-header-inner">
        <div className="hs-brand-group">
          <div className="hs-brand-title">
            <span className="hs-brand-jp" aria-hidden="true">
              共有端末
            </span>
            <div className="hs-brand-copy">
              <h1 className="hs-domain" title={`HOSTSHARE // ${domain}`}>
                HOSTSHARE // {domain}
              </h1>
              <div className="hs-brand-sub">
                <span>CLIENT MEDIA TERMINAL</span>
              </div>
            </div>
          </div>

          <span
            className="eu-badge hs-status-plate"
            data-variant={statusVariant}
            role="status"
            aria-live="polite"
          >
            <span className={`hs-status-dot hs-dot-${connection}`} aria-hidden="true" />
            {statusLabel}
          </span>
        </div>

        <div className="hs-header-actions">
          <SegmentedControl<EvaTheme>
            className="eu-seg eu-theme-seg"
            aria-label="Client visual theme"
            value={theme}
            onValueChange={(next) => {
              if (next) onThemeChange(next);
            }}
          >
            {EVA_THEMES.map((item) => (
              <SegmentedControlItem key={item.id} value={item.id} className="eu-seg-item">
                {item.label}
              </SegmentedControlItem>
            ))}
          </SegmentedControl>

          <span
            className="hs-user-chip"
            title={`Authenticated as ${username}`}
          >
            <span className="hs-user-label">ID:</span>
            <strong className="hs-user-name">{username}</strong>
          </span>

          <button
            type="button"
            className="eu-btn hs-btn-sm"
            data-variant="primary"
            onClick={onOpenRequestDrawer}
          >
            Request a File
          </button>

          <button
            type="button"
            className="eu-btn hs-btn-sm"
            onClick={onLogout}
          >
            Sign Out
          </button>
        </div>
      </div>
    </header>
  );
}
