import { formatCount } from '../api';
import type { AdminSessionItem, AuditLogItem } from '../securityApi';

interface SecurityTablesProps {
  sessions: readonly AdminSessionItem[];
  auditLogs: readonly AuditLogItem[];
  revokingId: string | null;
  onRefresh: () => void;
  onRevoke: (session: AdminSessionItem) => void;
}

function formatShortTime(iso: string): string {
  const ms = Date.parse(iso);
  if (!Number.isFinite(ms)) return iso;
  return new Date(ms).toLocaleString([], {
    month: 'short',
    day: '2-digit',
    hour: '2-digit',
    minute: '2-digit',
    second: '2-digit',
  });
}

function auditBadgeVariant(eventType: string): string | undefined {
  if (
    eventType === 'login_failed' ||
    eventType === 'login_rate_limited' ||
    eventType === 'session_revoked'
  ) {
    return 'emergency';
  }
  if (eventType === 'login_success' || eventType === 'download') {
    return 'mint';
  }
  return undefined;
}

export function SecurityTables({
  sessions,
  auditLogs,
  revokingId,
  onRefresh,
  onRevoke,
}: SecurityTablesProps) {
  return (
    <>
      <section className="ha-card" aria-label="Active Client Sessions">
        <div className="ha-section-head">
          <h2 className="ha-section-title">
            ACTIVE SESSIONS ({formatCount(sessions.length)})
            <span className="ha-section-jp" aria-hidden="true">
              接続一覧
            </span>
          </h2>
          <button type="button" className="eu-btn ha-btn-sm" onClick={onRefresh}>
            REFRESH
          </button>
        </div>

        {sessions.length === 0 ? (
          <div className="ha-empty">No active authenticated client sessions.</div>
        ) : (
          <div className="eu-table-wrap">
            <table className="eu-table">
              <thead>
                <tr>
                  <th>USER</th>
                  <th>CLIENT IP</th>
                  <th>SESSION ID</th>
                  <th>LAST SEEN</th>
                  <th>EXPIRES</th>
                  <th>ACTION</th>
                </tr>
              </thead>
              <tbody>
                {sessions.map((s) => (
                  <tr key={s.id}>
                    <td className="ha-cell-wrap">
                      <strong>{s.username}</strong>
                    </td>
                    <td className="ha-cell-num">{s.client_ip}</td>
                    <td className="ha-cell-num" title={s.id}>
                      {s.id.slice(0, 8)}...
                    </td>
                    <td className="ha-cell-num">{formatShortTime(s.last_seen_at)}</td>
                    <td className="ha-cell-num">{formatShortTime(s.expires_at)}</td>
                    <td className="ha-cell-actions">
                      <button
                        type="button"
                        className="eu-btn ha-btn-sm"
                        data-variant="emergency"
                        disabled={revokingId === s.id}
                        onClick={() => onRevoke(s)}
                      >
                        {revokingId === s.id ? 'REVOKING...' : 'REVOKE'}
                      </button>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </section>

      <section className="ha-card" aria-label="Security Audit Log">
        <div className="ha-section-head">
          <h2 className="ha-section-title">
            SECURITY &amp; TRANSFER AUDIT LOG
            <span className="ha-section-jp" aria-hidden="true">
              監査記録
            </span>
          </h2>
          <span className="eu-badge">LATEST {formatCount(auditLogs.length)}</span>
        </div>

        {auditLogs.length === 0 ? (
          <div className="ha-empty">No audit events recorded yet.</div>
        ) : (
          <div className="eu-table-wrap">
            <table className="eu-table">
              <thead>
                <tr>
                  <th>TIME</th>
                  <th>EVENT</th>
                  <th>USER</th>
                  <th>CLIENT IP</th>
                  <th>DETAIL</th>
                </tr>
              </thead>
              <tbody>
                {auditLogs.map((entry) => (
                  <tr key={entry.id}>
                    <td className="ha-cell-num">{formatShortTime(entry.created_at)}</td>
                    <td>
                      <span className="eu-badge" data-variant={auditBadgeVariant(entry.event_type)}>
                        {entry.event_type.toUpperCase()}
                      </span>
                    </td>
                    <td className="ha-cell-wrap">{entry.username || '—'}</td>
                    <td className="ha-cell-num">{entry.client_ip || '—'}</td>
                    <td className="ha-cell-wrap">{entry.detail}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </section>
    </>
  );
}
