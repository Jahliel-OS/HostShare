import { SegmentedControl, SegmentedControlItem } from '@ui-sdk/react/segmented-control';
import { EVA_THEMES, type EvaTheme } from '@/components/evangelion/theme';

interface AdminHeaderProps {
  domain: string;
  publicUrl: string;
  hostOnline: boolean;
  theme: EvaTheme;
  powerBusy: boolean;
  onThemeChange: (next: EvaTheme) => void;
  onRequestOffline: () => void;
  onBringOnline: () => void;
}

export function AdminHeader({
  domain,
  publicUrl,
  hostOnline,
  theme,
  powerBusy,
  onThemeChange,
  onRequestOffline,
  onBringOnline,
}: AdminHeaderProps) {
  return (
    <header className="ha-header">
      <div className="ha-brand">
        <span className="ha-brand-jp" aria-hidden="true">
          監視制御盤
        </span>
        <div className="ha-brand-copy">
          <h1 className="ha-brand-title">HOSTSHARE // {domain}</h1>
          <div className="ha-brand-sub">
            <span>LOCALHOST CONSOLE (127.0.0.1)</span>
            {hostOnline ? (
              <a
                className="ha-client-link"
                href={publicUrl}
                target="_blank"
                rel="noreferrer"
              >
                CLIENT: {publicUrl}
              </a>
            ) : (
              <span>CLIENT LISTENER SUSPENDED</span>
            )}
          </div>
        </div>
      </div>

      <div className="ha-header-controls">
        <span
          className="eu-badge"
          data-variant={hostOnline ? 'mint' : 'red-plate'}
          role="status"
          aria-live="polite"
        >
          {hostOnline ? 'PATTERN: ONLINE' : 'STATUS: OFFLINE'}
        </span>

        <SegmentedControl<EvaTheme>
          className="eu-seg eu-theme-seg"
          aria-label="Console visual theme"
          value={theme}
          onValueChange={(next) => {
            if (next) onThemeChange(next);
          }}
        >
          {EVA_THEMES.map((item) => (
            <SegmentedControlItem
              key={item.id}
              value={item.id}
              className="eu-seg-item"
            >
              {item.label}
            </SegmentedControlItem>
          ))}
        </SegmentedControl>

        {hostOnline ? (
          <button
            type="button"
            className="eu-btn"
            data-variant="emergency"
            disabled={powerBusy}
            onClick={onRequestOffline}
          >
            {powerBusy ? 'CUTTING...' : 'GO OFFLINE'}
          </button>
        ) : (
          <button
            type="button"
            className="eu-btn"
            data-variant="nominal"
            disabled={powerBusy}
            onClick={onBringOnline}
          >
            {powerBusy ? 'BOOTING...' : 'COME ONLINE'}
          </button>
        )}
      </div>
    </header>
  );
}
