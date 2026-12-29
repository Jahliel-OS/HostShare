import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  ApiError,
  fetchAuthStatus,
  fetchFiles,
  fetchHostInfo,
  fetchWatched,
  logoutClient,
  upsertWatched,
} from '../shared/api';
import type {
  AuthMode,
  ConnectionStatus,
  FileItem,
  LoginResponse,
  WatchedRecord,
} from '../shared/types';
import { defaultWebSocketUrl, HostStatusClient } from '../shared/ws';
import { DownloadTray } from './components/DownloadTray';
import { FileCard } from './components/FileCard';
import { HeaderBar } from './components/HeaderBar';
import { LoginGate } from './components/LoginGate';
import { MediaModal } from './components/MediaModal';
import { RequestDrawer } from './components/RequestDrawer';
import { Toolbar } from './components/Toolbar';
import { DownloadManager } from './download/manager';
import type { DownloadTask } from './download/types';
import { sortFiles, type SortDirection, type SortMode } from './sorting';
import {
  loadLocalWatched,
  loadStoredUsername,
  mergeWatchedRecords,
  saveLocalWatched,
  saveStoredUsername,
} from './watched';

export function ClientApp() {
  const [domain, setDomain] = useState('HostShare');
  const [authChecked, setAuthChecked] = useState(false);
  const [authenticated, setAuthenticated] = useState(false);
  const [authMode, setAuthMode] = useState<AuthMode>('open');
  const [authNotice, setAuthNotice] = useState<string | null>(null);

  const [connection, setConnection] = useState<ConnectionStatus>('connecting');
  const [retryAttempt, setRetryAttempt] = useState(0);

  const [files, setFiles] = useState<FileItem[]>([]);
  const [loading, setLoading] = useState(true);
  const [loadError, setLoadError] = useState<string | null>(null);

  const [username, setUsername] = useState<string>(() => loadStoredUsername());
  const [watchedMap, setWatchedMap] = useState<Record<string, WatchedRecord>>(() =>
    loadLocalWatched(loadStoredUsername()),
  );

  const [query, setQuery] = useState('');
  const [sortMode, setSortMode] = useState<SortMode>('date');
  const [sortDirection, setSortDirection] = useState<SortDirection>('desc');
  const [shuffleSeed, setShuffleSeed] = useState<number>(1);

  const [activeFile, setActiveFile] = useState<FileItem | null>(null);
  const [requestDrawerOpen, setRequestDrawerOpen] = useState(false);
  const [downloadTasks, setDownloadTasks] = useState<DownloadTask[]>([]);

  const handleUnauthorized = useCallback((reason?: string) => {
    downloadManagerRef.current?.pauseForAuth();
    setAuthenticated(false);
    setActiveFile(null);
    setRequestDrawerOpen(false);
    setAuthNotice(
      reason ?? 'Your session expired or was revoked by the Host. Sign in again to continue.',
    );
    void fetchAuthStatus()
      .then((st) => {
        setAuthMode(st.mode);
        if (st.domain) {
          setDomain(st.domain);
        }
      })
      .catch(() => {
        // Keep last known auth mode/domain if Host is momentarily unreachable.
      });
  }, []);

  const downloadManagerRef = useRef<DownloadManager | null>(null);
  if (downloadManagerRef.current === null) {
    downloadManagerRef.current = new DownloadManager({
      onChange: (tasks) => setDownloadTasks(tasks),
      onAuthRequired: () =>
        handleUnauthorized('Session expired during transfer — sign in to resume.'),
    });
  }

  // Check authentication status on initial page boot.
  useEffect(() => {
    const controller = new AbortController();
    void fetchAuthStatus(controller.signal)
      .then((status) => {
        setAuthMode(status.mode);
        if (status.domain) {
          setDomain(status.domain);
        }
        if (status.authenticated) {
          if (status.username) {
            const saved = saveStoredUsername(status.username);
            setUsername(saved);
          }
          setAuthenticated(true);
        } else {
          setAuthenticated(false);
        }
      })
      .catch(() => {
        setAuthenticated(false);
      })
      .finally(() => {
        setAuthChecked(true);
      });
    return () => controller.abort();
  }, []);

  const refreshCatalog = useCallback(
    async (signal?: AbortSignal) => {
      try {
        const [fileList, info] = await Promise.all([
          fetchFiles(signal),
          fetchHostInfo(signal).catch(() => null),
        ]);
        setFiles(fileList);
        if (info?.domain) {
          setDomain(info.domain);
        }
        setLoadError(null);
      } catch (err: unknown) {
        if (err instanceof DOMException && err.name === 'AbortError') {
          return;
        }
        if (err instanceof ApiError && err.status === 401) {
          handleUnauthorized();
          return;
        }
        setLoadError(
          err instanceof ApiError ? err.message : 'Unable to reach Host catalog right now.',
        );
      } finally {
        setLoading(false);
      }
    },
    [handleUnauthorized],
  );

  // Load catalog once authenticated.
  useEffect(() => {
    if (!authenticated) {
      return;
    }
    setLoading(true);
    const controller = new AbortController();
    void refreshCatalog(controller.signal);
    return () => controller.abort();
  }, [authenticated, refreshCatalog]);

  // Subscribe to Option A WebSocket heartbeat once authenticated.
  const prevConnRef = useRef<ConnectionStatus>('connecting');
  useEffect(() => {
    if (!authenticated) {
      setConnection('connecting');
      prevConnRef.current = 'connecting';
      return;
    }

    const wsClient = new HostStatusClient(
      defaultWebSocketUrl(),
      (update) => {
        if (update.domain) {
          setDomain(update.domain);
        }
        setRetryAttempt(update.retryAttempt);
        setConnection(update.connection);

        const isOnline = update.connection === 'online';
        downloadManagerRef.current?.setHostOnline(isOnline);

        if (prevConnRef.current !== 'online' && isOnline) {
          void refreshCatalog();
        }
        prevConnRef.current = update.connection;
      },
      () => {
        void refreshCatalog();
      },
      () => {
        handleUnauthorized('Your session was revoked by the Host.');
      },
    );
    wsClient.start();
    return () => wsClient.stop();
  }, [authenticated, refreshCatalog, handleUnauthorized]);

  // Sync per-username watched records from localStorage + backend API.
  useEffect(() => {
    if (!authenticated) {
      return;
    }
    const local = loadLocalWatched(username);
    setWatchedMap(local);

    const controller = new AbortController();
    void fetchWatched(username, controller.signal)
      .then((remote) => {
        setWatchedMap((current) => {
          const merged = mergeWatchedRecords(current, remote);
          saveLocalWatched(username, merged);
          return merged;
        });
      })
      .catch((err: unknown) => {
        if (err instanceof ApiError && err.status === 401) {
          handleUnauthorized();
        }
      });
    return () => controller.abort();
  }, [authenticated, username, handleUnauthorized]);

  const handleAuthenticated = useCallback((res: LoginResponse) => {
    const saved = saveStoredUsername(res.username);
    setUsername(saved);
    if (res.domain) {
      setDomain(res.domain);
    }
    setAuthNotice(null);
    setAuthenticated(true);
    downloadManagerRef.current?.resumeAfterAuth();
  }, []);

  const handleLogout = useCallback(async () => {
    downloadManagerRef.current?.pauseForAuth();
    try {
      await logoutClient();
    } catch {
      // Clear client auth UI state even if Host is unreachable.
    }
    setAuthenticated(false);
    setActiveFile(null);
    setRequestDrawerOpen(false);
    setAuthNotice('You signed out.');
    void fetchAuthStatus()
      .then((st) => {
        setAuthMode(st.mode);
        if (st.domain) setDomain(st.domain);
      })
      .catch(() => {});
  }, []);

  const handleSaveProgress = useCallback(
    (file: FileItem, watched: boolean, positionSeconds: number) => {
      const updated: WatchedRecord = {
        file_id: file.id,
        watched,
        position_seconds: Math.max(0, positionSeconds),
        updated_at: new Date().toISOString(),
      };
      setWatchedMap((prev) => {
        const next = { ...prev, [file.id]: updated };
        saveLocalWatched(username, next);
        return next;
      });
      void upsertWatched(file.id, username, watched, positionSeconds).catch((err: unknown) => {
        if (err instanceof ApiError && err.status === 401) {
          handleUnauthorized();
        }
      });
    },
    [username, handleUnauthorized],
  );

  const handleToggleWatched = useCallback(
    (file: FileItem) => {
      const current = watchedMap[file.id];
      handleSaveProgress(file, !current?.watched, current?.position_seconds ?? 0);
    },
    [watchedMap, handleSaveProgress],
  );

  const handleSelectSort = useCallback(
    (mode: SortMode) => {
      if (mode === sortMode && mode !== 'random') {
        setSortDirection((prev) => (prev === 'desc' ? 'asc' : 'desc'));
        return;
      }
      setSortMode(mode);
      if (mode === 'watched') {
        setSortDirection('asc');
      } else {
        setSortDirection('desc');
      }
    },
    [sortMode],
  );

  const handleShuffle = useCallback(() => {
    setSortMode('random');
    setShuffleSeed((prev) => prev + 1);
  }, []);

  const handleStartDownload = useCallback((file: FileItem) => {
    void downloadManagerRef.current?.startDownload(file);
  }, []);

  const handleSaveReady = useCallback((taskId: string) => {
    void downloadManagerRef.current?.saveReadyDownload(taskId);
  }, []);

  const downloadByFileId = useMemo(() => {
    const map = new Map<string, DownloadTask>();
    for (const task of downloadTasks) {
      map.set(task.file.id, task);
    }
    return map;
  }, [downloadTasks]);

  const visibleFiles = useMemo(() => {
    const q = query.trim().toLowerCase();
    const filtered = q ? files.filter((f) => f.name.toLowerCase().includes(q)) : files;
    return sortFiles(filtered, sortMode, sortDirection, watchedMap, shuffleSeed);
  }, [files, query, sortMode, sortDirection, watchedMap, shuffleSeed]);

  const pausedAuthCount = downloadTasks.filter((t) => t.status === 'paused_auth').length;
  const hostOnline = connection !== 'offline';

  if (!authChecked) {
    return (
      <div className="hs-app">
        <main className="hs-main">
          <div className="hs-empty-state" role="status">
            Connecting to Host...
          </div>
        </main>
      </div>
    );
  }

  return (
    <div className="hs-app">
      {!authenticated ? (
        <LoginGate
          domain={domain}
          mode={authMode}
          initialUsername={username}
          notice={authNotice}
          pausedDownloadCount={pausedAuthCount}
          onAuthenticated={handleAuthenticated}
        />
      ) : (
        <>
          <HeaderBar
            domain={domain}
            connection={connection}
            retryAttempt={retryAttempt}
            username={username}
            onOpenRequestDrawer={() => setRequestDrawerOpen(true)}
            onLogout={() => void handleLogout()}
          />

          <main className="hs-main">
            {connection === 'offline' && downloadTasks.length === 0 && (
              <div className="hs-offline-banner" role="alert">
                <strong>Host Offline — Download Paused</strong>
                <span>
                  The Host is currently unreachable. Reconnecting automatically via heartbeat...
                </span>
              </div>
            )}

            <Toolbar
              query={query}
              onQueryChange={setQuery}
              sortMode={sortMode}
              sortDirection={sortDirection}
              onSelectSort={handleSelectSort}
              onShuffle={handleShuffle}
              visibleCount={visibleFiles.length}
              totalCount={files.length}
            />

            {loading ? (
              <div className="hs-empty-state" role="status">
                Loading shared files...
              </div>
            ) : loadError && files.length === 0 ? (
              <div className="hs-empty-state" role="alert">
                <p>{loadError}</p>
                <button
                  type="button"
                  className="hs-btn hs-btn-primary"
                  onClick={() => void refreshCatalog()}
                >
                  Retry
                </button>
              </div>
            ) : visibleFiles.length === 0 ? (
              <div className="hs-empty-state">
                {files.length === 0
                  ? 'No shared files are currently available on this Host.'
                  : 'No files match your filter.'}
              </div>
            ) : (
              <section className="hs-grid" aria-label="Shared files">
                {visibleFiles.map((file) => (
                  <FileCard
                    key={file.id}
                    file={file}
                    watched={watchedMap[file.id]}
                    downloadTask={downloadByFileId.get(file.id)}
                    hostOnline={hostOnline}
                    onOpen={setActiveFile}
                    onDownload={handleStartDownload}
                    onSaveReady={handleSaveReady}
                    onToggleWatched={handleToggleWatched}
                  />
                ))}
              </section>
            )}
          </main>

          {activeFile && (
            <MediaModal
              file={activeFile}
              watched={watchedMap[activeFile.id]}
              downloadTask={downloadByFileId.get(activeFile.id)}
              connection={connection}
              onClose={() => setActiveFile(null)}
              onDownload={handleStartDownload}
              onSaveReady={handleSaveReady}
              onSaveProgress={handleSaveProgress}
            />
          )}

          <RequestDrawer
            open={requestDrawerOpen}
            username={username}
            hostOnline={hostOnline}
            onClose={() => setRequestDrawerOpen(false)}
          />
        </>
      )}

      <DownloadTray
        tasks={downloadTasks}
        connection={connection}
        onPause={(id) => downloadManagerRef.current?.pauseDownload(id)}
        onResume={(id) => downloadManagerRef.current?.resumeDownload(id)}
        onSaveReady={(id) => void downloadManagerRef.current?.saveReadyDownload(id)}
        onRestart={(id) => void downloadManagerRef.current?.restartDownload(id)}
        onCancel={(id) => void downloadManagerRef.current?.cancelDownload(id)}
      />
    </div>
  );
}
