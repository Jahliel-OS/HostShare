import { useEffect, useState, type FormEvent } from 'react';
import { Switch, SwitchThumb } from '@ui-sdk/react/switch';
import { AdminApiError } from '../api';
import {
  updateTransportConfig,
  type TransportMode,
  type TransportStatusResponse,
} from '../securityApi';

interface TransportPanelProps {
  transport: TransportStatusResponse;
  onRefresh: () => Promise<void>;
}

const FUNNEL_WARNING_TEXT =
  'Tailscale Funnel routes public internet traffic through Tailscale relay servers, which imposes bandwidth limits on large HD/4K movie streams. Prefer Private Tailnet mode (uncapped P2P) or Direct/Reverse Proxy for high-bitrate video.';

export function TransportPanel({ transport, onRefresh }: TransportPanelProps) {
  const [mode, setMode] = useState<TransportMode>(transport.mode);
  const [publicUrlOverride, setPublicUrlOverride] = useState(
    transport.mode === 'direct' ? transport.public_url : '',
  );
  const [trustedProxiesRaw, setTrustedProxiesRaw] = useState(
    (transport.trusted_proxies ?? ['127.0.0.1/32']).join(', '),
  );
  const [tsnetHostname, setTsnetHostname] = useState(transport.tsnet_hostname || 'hostshare');
  const [tsnetFunnel, setTsnetFunnel] = useState(transport.tsnet_funnel);

  const [saving, setSaving] = useState(false);
  const [copiedUrl, setCopiedUrl] = useState(false);
  const [feedback, setFeedback] = useState<{ ok: boolean; text: string } | null>(null);

  const serverProxiesKey = (transport.trusted_proxies ?? ['127.0.0.1/32']).join(', ');

  useEffect(() => {
    setMode(transport.mode);
    setTrustedProxiesRaw(serverProxiesKey);
    setTsnetHostname(transport.tsnet_hostname || 'hostshare');
    setTsnetFunnel(transport.tsnet_funnel);
    if (transport.mode === 'direct') {
      setPublicUrlOverride(
        transport.public_url !== `http://${transport.effective_bind_addr}`
          ? transport.public_url
          : '',
      );
    }
  }, [
    transport.mode,
    transport.public_url,
    transport.effective_bind_addr,
    serverProxiesKey,
    transport.tsnet_hostname,
    transport.tsnet_funnel,
  ]);

  const handleSave = async (e: FormEvent<HTMLFormElement>) => {
    e.preventDefault();
    setSaving(true);
    setFeedback(null);
    try {
      const proxies = trustedProxiesRaw
        .split(',')
        .map((s) => s.trim())
        .filter((s) => s.length > 0);

      await updateTransportConfig({
        mode,
        public_url: mode === 'direct' ? publicUrlOverride.trim() : undefined,
        trusted_proxies: proxies,
        tsnet_hostname: tsnetHostname.trim(),
        tsnet_funnel: tsnetFunnel,
      });
      setFeedback({
        ok: true,
        text: `Transport updated to ${mode.toUpperCase()} mode.`,
      });
      await onRefresh();
    } catch (err: unknown) {
      setFeedback({
        ok: false,
        text: err instanceof AdminApiError ? err.message : 'Failed to apply transport settings.',
      });
    } finally {
      setSaving(false);
    }
  };

  const handleCopyURL = async () => {
    if (!transport.public_url) return;
    try {
      await navigator.clipboard.writeText(transport.public_url);
      setCopiedUrl(true);
      window.setTimeout(() => setCopiedUrl(false), 1800);
    } catch {
      setFeedback({ ok: false, text: 'Clipboard copy blocked; copy the URL manually.' });
    }
  };

  return (
    <div className="ha-panel-grid">
      <section className="ha-card" aria-label="Pluggable Transport Configuration">
        <div className="ha-section-head">
          <h2 className="ha-section-title">
            EXTERNAL TRANSPORT LISTENER
            <span className="ha-section-jp" aria-hidden="true">
              通信経路
            </span>
          </h2>
          <span className="eu-badge" data-variant={transport.running ? 'mint' : 'emergency'}>
            {transport.mode.toUpperCase()} · {transport.running ? 'LISTENING' : 'OFFLINE'}
          </span>
        </div>

        <form onSubmit={(e) => void handleSave(e)} className="ha-form-grid">
          <div className="eu-field ha-form-full">
            <span className="eu-field-label">TRANSPORT MODE</span>
            <div className="ha-mode-group" role="radiogroup" aria-label="Transport listener mode">
              <button
                type="button"
                role="radio"
                aria-checked={mode === 'direct'}
                className={`eu-btn ha-btn-sm ${mode === 'direct' ? 'ha-mode-active' : ''}`}
                data-variant={mode === 'direct' ? 'primary' : undefined}
                onClick={() => setMode('direct')}
              >
                DIRECT / REVERSE PROXY
              </button>
              <button
                type="button"
                role="radio"
                aria-checked={mode === 'tsnet'}
                className={`eu-btn ha-btn-sm ${mode === 'tsnet' ? 'ha-mode-active' : ''}`}
                data-variant={mode === 'tsnet' ? 'primary' : undefined}
                onClick={() => setMode('tsnet')}
              >
                TAILSCALE TSNET
              </button>
            </div>
          </div>

          {mode === 'direct' ? (
            <>
              <div className="eu-field ha-form-full">
                <label className="eu-field-label" htmlFor="ha-public-url">
                  PUBLIC URL OVERRIDE (OPTIONAL REVERSE PROXY)
                </label>
                <input
                  id="ha-public-url"
                  type="url"
                  className="eu-input"
                  value={publicUrlOverride}
                  placeholder="https://media.example.com (blank = local bind URL)"
                  onChange={(e) => setPublicUrlOverride(e.target.value)}
                />
              </div>
              <div className="eu-field ha-form-full">
                <label className="eu-field-label" htmlFor="ha-trusted-proxies">
                  TRUSTED PROXY CIDRS (COMMA-SEPARATED)
                </label>
                <input
                  id="ha-trusted-proxies"
                  type="text"
                  className="eu-input"
                  value={trustedProxiesRaw}
                  placeholder="127.0.0.1/32, 10.0.0.0/8"
                  onChange={(e) => setTrustedProxiesRaw(e.target.value)}
                />
              </div>
            </>
          ) : (
            <>
              <div className="eu-field">
                <label className="eu-field-label" htmlFor="ha-tsnet-host">
                  TSNET NODE HOSTNAME
                </label>
                <input
                  id="ha-tsnet-host"
                  type="text"
                  className="eu-input"
                  value={tsnetHostname}
                  maxLength={63}
                  placeholder="my-host"
                  onChange={(e) => setTsnetHostname(e.target.value)}
                />
              </div>

              <div className="eu-field">
                <span className="eu-field-label">STATE DIRECTORY</span>
                <div className="ha-readonly-value" title={transport.tsnet_state_dir}>
                  {transport.tsnet_state_dir || '.hostshare-tsnet'}
                </div>
              </div>

              <div className="eu-field ha-form-full">
                <div className="ha-actions-row">
                  <span className="eu-field-label">
                    TAILSCALE FUNNEL (PUBLIC HTTPS *.TS.NET)
                  </span>
                  <Switch
                    className="eu-switch"
                    checked={tsnetFunnel}
                    onCheckedChange={setTsnetFunnel}
                    aria-label="Enable Tailscale Funnel public HTTPS access"
                  >
                    <SwitchThumb className="eu-switch-thumb" />
                  </Switch>
                </div>
              </div>

              <div className="ha-form-full">
                <div
                  className="eu-alert"
                  data-variant={tsnetFunnel ? 'emergency' : undefined}
                  role="note"
                >
                  <div
                    className={tsnetFunnel ? 'eu-alert-hazard' : 'eu-alert-rail'}
                    aria-hidden="true"
                  />
                  <div className="eu-alert-body">
                    <div className="eu-alert-head">
                      <span className="eu-alert-jp" aria-hidden="true">
                        帯域注意
                      </span>
                      <span className="eu-alert-title">
                        FUNNEL RELAY BANDWIDTH LIMIT NOTICE
                      </span>
                    </div>
                    <p className="eu-alert-desc">
                      {transport.warning || FUNNEL_WARNING_TEXT}
                    </p>
                  </div>
                </div>
              </div>
            </>
          )}

          {feedback && (
            <div
              className={`ha-form-full ${feedback.ok ? 'ha-feedback' : 'ha-feedback-err'}`}
              role="status"
            >
              {feedback.text}
            </div>
          )}

          <div className="ha-form-full ha-actions-row">
            <button
              type="submit"
              className="eu-btn"
              data-variant="primary"
              disabled={saving}
            >
              {saving ? 'APPLYING...' : 'APPLY TRANSPORT'}
            </button>
            <span className="eu-badge" data-variant="mint">
              ADMIN ISOLATED ON 127.0.0.1
            </span>
          </div>
        </form>
      </section>

      <section className="ha-card" aria-label="Resolved Public Endpoint and Tailscale Status">
        <div className="ha-section-head">
          <h2 className="ha-section-title">
            RESOLVED PUBLIC ENDPOINT
            <span className="ha-section-jp" aria-hidden="true">
              公開URL
            </span>
          </h2>
          <span className="eu-badge" data-variant={transport.is_tls ? 'mint' : undefined}>
            {transport.is_tls ? 'TLS / HTTPS' : 'PLAIN HTTP'}
          </span>
        </div>

        <div className="ha-code-bar">
          <code className="ha-url-value" data-testid="resolved-public-url">
            {transport.public_url}
          </code>
          <button
            type="button"
            className="eu-btn ha-btn-sm"
            onClick={() => void handleCopyURL()}
          >
            {copiedUrl ? 'COPIED' : 'COPY URL'}
          </button>
        </div>

        <dl className="ha-kv-list">
          <div className="ha-kv-row">
            <dt>EFFECTIVE BIND</dt>
            <dd>{transport.effective_bind_addr || transport.bind_addr}</dd>
          </div>
          <div className="ha-kv-row">
            <dt>TRUSTED PROXIES</dt>
            <dd>{(transport.trusted_proxies ?? []).join(', ') || 'None (headers ignored)'}</dd>
          </div>
          <div className="ha-kv-row">
            <dt>TAILSCALE NODE STATE</dt>
            <dd>{transport.tailscale_state || (transport.mode === 'tsnet' ? 'Starting' : 'Inactive (Direct Mode)')}</dd>
          </div>
          {transport.tailscale_dns_name && (
            <div className="ha-kv-row">
              <dt>MAGICDNS NAME</dt>
              <dd>{transport.tailscale_dns_name}</dd>
            </div>
          )}
          {transport.tailscale_ips && transport.tailscale_ips.length > 0 && (
            <div className="ha-kv-row">
              <dt>TAILNET IPS</dt>
              <dd>{transport.tailscale_ips.join(', ')}</dd>
            </div>
          )}
        </dl>

        {transport.tailscale_auth_url && (
          <div className="eu-alert" role="status">
            <div className="eu-alert-rail" aria-hidden="true" />
            <div className="eu-alert-body">
              <div className="eu-alert-head">
                <span className="eu-alert-jp" aria-hidden="true">
                  端末認証
                </span>
                <span className="eu-alert-title">TAILSCALE NODE LOGIN REQUIRED</span>
              </div>
              <p className="eu-alert-desc">
                Approve this embedded node in your Tailnet:{' '}
                <a
                  href={transport.tailscale_auth_url}
                  target="_blank"
                  rel="noopener noreferrer"
                  className="ha-client-link"
                >
                  {transport.tailscale_auth_url}
                </a>
              </p>
            </div>
          </div>
        )}

        {transport.last_error && (
          <p className="ha-feedback-err" role="alert">
            Last transport error: {transport.last_error}
          </p>
        )}

        <div className="ha-funnel-note">
          <span className="eu-badge" data-variant="emergency">
            FUNNEL RELAY CAP
          </span>
          <span>
            Private Tailnet uses direct WireGuard P2P links (uncapped). Tailscale Funnel relays
            public HTTPS traffic and may throttle multi-gigabyte movies.
          </span>
        </div>
      </section>
    </div>
  );
}
