import { useCallback, useEffect, useState } from 'react';
import { Tabs, TabsList, TabsPanel, TabsTab } from '@ui-sdk/react/tabs';
import { EvaShell } from '@/components/evangelion/shell';
import { EvaStatTile } from '@/components/evangelion/sync/stat-tile';
import type { EvaTheme } from '@/components/evangelion/theme';
import type { FileRequestResponse } from '../shared/types';
import {
  AdminApiError,
  fetchFolders,
  fetchRequests,
  fetchTelemetry,
  formatCount,
  setHostPower,
  splitRateBPS,
  type SharedFolderItem,
  type TelemetryResponse,
} from './api';
import { AdminHeader } from './components/AdminHeader';
import { FoldersPanel } from './components/FoldersPanel';
import { KillSwitchDialog } from './components/KillSwitchDialog';
import { RequestsPanel } from './components/RequestsPanel';
import { SecurityPanel } from './components/SecurityPanel';
import { TelemetryPanel } from './components/TelemetryPanel';
import { TranscodePanel } from './components/TranscodePanel';
import { TransportPanel } from './components/TransportPanel';
import {
  DEFAULT_TRANSCODE_STATUS,
  fetchTranscodeStatus,
  type TranscodeStatusResponse,
} from './transcodeApi';
import {
  fetchAdminAuth,
  fetchAdminSessions,
  fetchAuditLogs,
  fetchTransportStatus,
  type AdminAuthResponse,
  type AdminSessionItem,
  type AuditLogItem,
  type TransportStatusResponse,
} from './securityApi';
import './admin.css';

const THEME_STORAGE_KEY = 'hostshare:admin:theme';
type AdminTab = 'telemetry' | 'security' | 'transport' | 'folders' | 'requests';

function loadSavedTheme(): EvaTheme {
  try {
    const raw = window.localStorage.getItem(THEME_STORAGE_KEY);
    if (raw === 'original' || raw === 'modern' || raw === 'mono') {
      return raw;
    }
  } catch {
    // Ignore storage access errors in private contexts.
  }
  return 'original';
}

const DEFAULT_TELEMETRY: TelemetryResponse = {
  host_online: true,
  domain: 'my-host',
  public_url: 'http://127.0.0.1:8080',
  active_clients: 0,
  current_upload_bps: 0,
  bandwidth_limit_bps: 0,
  max_concurrent_streams: 0,
  active_streams: 0,
  indexed_files: 0,
  pending_requests: 0,
  autostart_enabled: false,
  auth_mode: 'open',
  transport_mode: 'direct',
  active_sessions: 0,
};

const DEFAULT_AUTH: AdminAuthResponse = {
  mode: 'open',
  has_static_password: false,
  dynamic_ttl_seconds: 3600,
};

const DEFAULT_TRANSPORT: TransportStatusResponse = {
  mode: 'direct',
  running: true,
  bind_addr: '127.0.0.1:8080',
  effective_bind_addr: '127.0.0.1:8080',
  public_url: 'http://127.0.0.1:8080',
  trusted_proxies: ['127.0.0.1/32'],
  is_tls: false,
  tsnet_hostname: 'my-host',
  tsnet_state_dir: '.hostshare-tsnet',
  tsnet_funnel: false,
};

export function AdminApp() {
  const [theme, setTheme] = useState<EvaTheme>(() => loadSavedTheme());
  const [activeTab, setActiveTab] = useState<AdminTab>('telemetry');
  const [telemetry, setTelemetry] = useState<TelemetryResponse>(DEFAULT_TELEMETRY);
  const [folders, setFolders] = useState<SharedFolderItem[]>([]);
  const [requests, setRequests] = useState<FileRequestResponse[]>([]);
  const [authState, setAuthState] = useState<AdminAuthResponse>(DEFAULT_AUTH);
  const [sessions, setSessions] = useState<AdminSessionItem[]>([]);
  const [auditLogs, setAuditLogs] = useState<AuditLogItem[]>([]);
  const [transport, setTransport] = useState<TransportStatusResponse>(DEFAULT_TRANSPORT);
  const [transcode, setTranscode] = useState<TranscodeStatusResponse>(DEFAULT_TRANSCODE_STATUS);
  const [loadError, setLoadError] = useState<string | null>(null);
  const [killDialogOpen, setKillDialogOpen] = useState(false);
  const [powerBusy, setPowerBusy] = useState(false);

  const handleThemeChange = useCallback((next: EvaTheme) => {
    setTheme(next);
    try {
      window.localStorage.setItem(THEME_STORAGE_KEY, next);
    } catch {
      // Non-fatal.
    }
  }, []);

  const refreshAll = useCallback(async (signal?: AbortSignal) => {
    try {
      const [tel, folderList, reqList, authRes, sessList, auditList, trStatus, tcStatus] =
        await Promise.all([
          fetchTelemetry(signal),
          fetchFolders(signal),
          fetchRequests(signal),
          fetchAdminAuth(signal),
          fetchAdminSessions(signal),
          fetchAuditLogs(100, signal),
          fetchTransportStatus(signal),
          fetchTranscodeStatus(signal),
        ]);
      setTelemetry(tel);
      setFolders(folderList);
      setRequests(reqList);
      setAuthState(authRes);
      setSessions(sessList);
      setAuditLogs(auditList);
      setTransport(trStatus);
      setTranscode(tcStatus);
      setLoadError(null);
    } catch (err: unknown) {
      if (err instanceof DOMException && err.name === 'AbortError') return;
      setLoadError(
        err instanceof AdminApiError ? err.message : 'Unable to reach localhost Admin API.',
      );
    }
  }, []);

  const refreshLive = useCallback(async (signal?: AbortSignal) => {
    try {
      const [tel, sessList, trStatus, tcStatus] = await Promise.all([
        fetchTelemetry(signal),
        fetchAdminSessions(signal),
        fetchTransportStatus(signal),
        fetchTranscodeStatus(signal),
      ]);
      setTelemetry(tel);
      setSessions(sessList);
      setTransport(trStatus);
      setTranscode(tcStatus);
      setLoadError(null);
    } catch (err: unknown) {
      if (err instanceof DOMException && err.name === 'AbortError') return;
      setLoadError(
        err instanceof AdminApiError ? err.message : 'Lost connection to localhost Admin API.',
      );
    }
  }, []);

  useEffect(() => {
    const controller = new AbortController();
    void refreshAll(controller.signal);

    const timer = window.setInterval(() => {
      if (document.hidden) return;
      void refreshLive();
    }, 2500);

    return () => {
      controller.abort();
      window.clearInterval(timer);
    };
  }, [refreshAll, refreshLive]);

  const handleConfirmOffline = useCallback(async () => {
    setPowerBusy(true);
    try {
      await setHostPower(false);
      setKillDialogOpen(false);
      await refreshAll();
    } catch (err: unknown) {
      setLoadError(
        err instanceof AdminApiError ? err.message : 'Failed to take Host offline.',
      );
    } finally {
      setPowerBusy(false);
    }
  }, [refreshAll]);

  const handleBringOnline = useCallback(async () => {
    setPowerBusy(true);
    try {
      await setHostPower(true);
      await refreshAll();
    } catch (err: unknown) {
      setLoadError(
        err instanceof AdminApiError ? err.message : 'Failed to bring Host online.',
      );
    } finally {
      setPowerBusy(false);
    }
  }, [refreshAll]);

  const uploadReadout = splitRateBPS(telemetry.current_upload_bps);
  const capReadout =
    telemetry.bandwidth_limit_bps > 0
      ? splitRateBPS(telemetry.bandwidth_limit_bps)
      : { value: 'INF', unit: 'UNLIMITED' };

  return (
    <EvaShell theme={theme}>
      <div className="ha-console">
        <AdminHeader
          domain={telemetry.domain}
          publicUrl={telemetry.public_url}
          hostOnline={telemetry.host_online}
          theme={theme}
          powerBusy={powerBusy}
          onThemeChange={handleThemeChange}
          onRequestOffline={() => setKillDialogOpen(true)}
          onBringOnline={() => void handleBringOnline()}
        />

        {!telemetry.host_online && (
          <div className="eu-alert" data-variant="emergency" role="status">
            <div className="eu-alert-hazard" aria-hidden="true" />
            <div className="eu-alert-body">
              <div className="eu-alert-head">
                <span className="eu-alert-jp" aria-hidden="true">
                  接続遮断
                </span>
                <span className="eu-alert-title">
                  EXTERNAL TRANSPORT OFFLINE — KILL SWITCH ENGAGED
                </span>
              </div>
              <p className="eu-alert-desc">
                All external client traffic is blocked. Use COME ONLINE in the command header to
                resume sharing.
              </p>
            </div>
          </div>
        )}

        {loadError && (
          <div className="eu-alert" data-variant="emergency" role="alert">
            <div className="eu-alert-hazard" aria-hidden="true" />
            <div className="eu-alert-body">
              <div className="eu-alert-head">
                <span className="eu-alert-jp" aria-hidden="true">
                  警告
                </span>
                <span className="eu-alert-title">ADMIN API ERROR</span>
              </div>
              <p className="eu-alert-desc">{loadError}</p>
            </div>
          </div>
        )}

        <section className="ha-kpi-strip" aria-label="Live Host Telemetry Summary">
          <div className="eu-sync-readouts">
            <EvaStatTile
              label="UPLOAD RATE"
              labelJp="送信帯域"
              value={uploadReadout.value}
              unit={uploadReadout.unit}
              caption={
                telemetry.host_online
                  ? `${formatCount(telemetry.active_streams)} active stream(s)`
                  : 'Transport listener offline'
              }
              tone={!telemetry.host_online ? 'alert' : telemetry.current_upload_bps > 0 ? 'warn' : 'ok'}
            />
            <EvaStatTile
              label="ACTIVE SESSIONS"
              labelJp="接続認証"
              value={formatCount(sessions.length)}
              unit={`${formatCount(telemetry.active_clients)} WS`}
              caption={`Access Gate: ${authState.mode.toUpperCase()}`}
              tone={sessions.length > 0 ? 'ok' : 'default'}
            />
            <EvaStatTile
              label="INDEXED FILES"
              labelJp="登録媒体"
              value={formatCount(telemetry.indexed_files)}
              unit="FILES"
              caption={`${formatCount(folders.length)} shared root(s)`}
              tone="default"
            />
            <EvaStatTile
              label="BANDWIDTH CAP"
              labelJp="帯域制限"
              value={capReadout.value}
              unit={capReadout.unit}
              caption={`Transport: ${transport.mode.toUpperCase()}`}
              tone={telemetry.bandwidth_limit_bps > 0 ? 'warn' : 'ok'}
            />
          </div>
        </section>

        <Tabs<AdminTab>
          className="eu-tabs ha-tabs"
          value={activeTab}
          onValueChange={(next) => {
            if (next) {
              setActiveTab(next);
              void refreshAll();
            }
          }}
        >
          <TabsList className="eu-tablist" aria-label="Host Admin sections">
            <TabsTab value="telemetry" className="eu-tab">
              TELEMETRY &amp; LIMITS
            </TabsTab>
            <TabsTab value="security" className="eu-tab">
              ACCESS &amp; SECURITY
              <span className="ha-tab-badge">{formatCount(sessions.length)}</span>
            </TabsTab>
            <TabsTab value="transport" className="eu-tab">
              NETWORK / TRANSPORT
              <span className="ha-tab-badge">{transport.mode.toUpperCase()}</span>
            </TabsTab>
            <TabsTab value="folders" className="eu-tab">
              SHARED FOLDERS
              <span className="ha-tab-badge">{formatCount(folders.length)}</span>
            </TabsTab>
            <TabsTab value="requests" className="eu-tab">
              REQUEST INBOX
              <span className="ha-tab-badge">{formatCount(telemetry.pending_requests)}</span>
            </TabsTab>
          </TabsList>

          <TabsPanel value="telemetry" className="eu-tabpanel">
            <div className="ha-stack">
              <TelemetryPanel telemetry={telemetry} onSettingsSaved={refreshAll} />
              <TranscodePanel status={transcode} onStatusUpdated={setTranscode} />
            </div>
          </TabsPanel>

          <TabsPanel value="security" className="eu-tabpanel">
            <SecurityPanel
              authState={authState}
              sessions={sessions}
              auditLogs={auditLogs}
              onRefresh={refreshAll}
            />
          </TabsPanel>

          <TabsPanel value="transport" className="eu-tabpanel">
            <TransportPanel transport={transport} onRefresh={refreshAll} />
          </TabsPanel>

          <TabsPanel value="folders" className="eu-tabpanel">
            <FoldersPanel folders={folders} onRefresh={refreshAll} />
          </TabsPanel>

          <TabsPanel value="requests" className="eu-tabpanel">
            <RequestsPanel requests={requests} onRefresh={refreshAll} />
          </TabsPanel>
        </Tabs>

        <KillSwitchDialog
          open={killDialogOpen}
          domain={telemetry.domain}
          activeClients={telemetry.active_clients}
          busy={powerBusy}
          onOpenChange={setKillDialogOpen}
          onConfirmOffline={() => void handleConfirmOffline()}
        />
      </div>
    </EvaShell>
  );
}
