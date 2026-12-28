import { useMemo, useState } from 'react';
import type { FileRequestResponse } from '../../shared/types';
import { AdminApiError, formatCount, updateRequestStatus } from '../api';

type RequestFilter = 'all' | 'pending' | 'fulfilled' | 'dismissed';

interface RequestsPanelProps {
  requests: FileRequestResponse[];
  onRefresh: () => Promise<void>;
}

function statusBadgeVariant(status: string): string | undefined {
  if (status === 'fulfilled') return 'mint';
  if (status === 'dismissed') return 'monolith';
  return undefined;
}

export function RequestsPanel({ requests, onRefresh }: RequestsPanelProps) {
  const [filter, setFilter] = useState<RequestFilter>('all');
  const [busyId, setBusyId] = useState<string | null>(null);
  const [errorText, setErrorText] = useState<string | null>(null);

  const counts = useMemo(() => {
    let pending = 0;
    let fulfilled = 0;
    let dismissed = 0;
    for (const r of requests) {
      if (r.status === 'fulfilled') fulfilled += 1;
      else if (r.status === 'dismissed') dismissed += 1;
      else pending += 1;
    }
    return { all: requests.length, pending, fulfilled, dismissed };
  }, [requests]);

  const visible = useMemo(() => {
    if (filter === 'all') return requests;
    return requests.filter((r) => r.status === filter);
  }, [requests, filter]);

  async function handleTransition(id: string, status: 'fulfilled' | 'dismissed') {
    setErrorText(null);
    setBusyId(id);
    try {
      await updateRequestStatus(id, status);
      await onRefresh();
    } catch (err: unknown) {
      setErrorText(
        err instanceof AdminApiError ? err.message : 'Failed to update request status.',
      );
    } finally {
      setBusyId(null);
    }
  }

  return (
    <section className="ha-card" aria-label="1-Way Client Request Inbox">
      <div className="ha-section-head">
        <h2 className="ha-section-title">
          1-WAY CLIENT REQUEST INBOX
          <span className="ha-section-jp">要請受信箱</span>
        </h2>
        <div className="ha-presets" role="group" aria-label="Filter file requests by status">
          {(['all', 'pending', 'fulfilled', 'dismissed'] as const).map((key) => (
            <button
              key={key}
              type="button"
              className="eu-btn ha-btn-sm"
              data-variant={filter === key ? 'primary' : undefined}
              onClick={() => setFilter(key)}
            >
              {key.toUpperCase()} ({formatCount(counts[key])})
            </button>
          ))}
        </div>
      </div>

      {errorText && (
        <div className="ha-feedback-err" role="alert">
          {errorText}
        </div>
      )}

      {visible.length === 0 ? (
        <div className="ha-empty">
          {requests.length === 0
            ? 'No client file requests have arrived yet.'
            : `No requests with status "${filter}".`}
        </div>
      ) : (
        <div className="eu-table-wrap">
          <table className="eu-table">
            <thead>
              <tr>
                <th scope="col">CLIENT</th>
                <th scope="col">REQUEST MESSAGE</th>
                <th scope="col">STATUS</th>
                <th scope="col">RECEIVED</th>
                <th scope="col">ACTIONS</th>
              </tr>
            </thead>
            <tbody>
              {visible.map((req) => {
                const isBusy = busyId === req.id;
                const formattedTime = new Date(req.created_at).toLocaleString();
                return (
                  <tr key={req.id}>
                    <td className="ha-cell-wrap">
                      <strong>{req.client_name}</strong>
                    </td>
                    <td className="ha-cell-wrap">{req.message}</td>
                    <td>
                      <span
                        className="eu-badge"
                        data-variant={statusBadgeVariant(req.status)}
                      >
                        {req.status.toUpperCase()}
                      </span>
                    </td>
                    <td className="ha-cell-num eu-td-mono">{formattedTime}</td>
                    <td className="ha-cell-actions">
                      <div className="ha-inline-actions">
                        <button
                          type="button"
                          className="eu-btn ha-btn-sm"
                          data-variant="nominal"
                          disabled={isBusy || req.status === 'fulfilled'}
                          onClick={() => void handleTransition(req.id, 'fulfilled')}
                        >
                          FULFILL
                        </button>
                        <button
                          type="button"
                          className="eu-btn ha-btn-sm"
                          data-variant="monolith"
                          disabled={isBusy || req.status === 'dismissed'}
                          onClick={() => void handleTransition(req.id, 'dismissed')}
                        >
                          DISMISS
                        </button>
                      </div>
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>
      )}
    </section>
  );
}
