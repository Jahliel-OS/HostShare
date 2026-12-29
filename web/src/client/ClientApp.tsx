import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { EvaShell } from '@/components/evangelion/shell';
import type { EvaTheme } from '@/components/evangelion/theme';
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
import { BreadcrumbBar } from './components/BreadcrumbBar';
import { DownloadTray } from './components/DownloadTray';
import { FileCard } from './components/FileCard';
import { FolderCard } from './components/FolderCard';
import { HeaderBar } from './components/HeaderBar';
import { LoginGate } from './components/LoginGate';
import { MediaModal } from './components/MediaModal';
import { RequestDrawer } from './components/RequestDrawer';
import { Toolbar } from './components/Toolbar';
import { DownloadManager } from './download/manager';
import type { DownloadTask } from './download/types';
import {
  ALL_SHARES_LOCATION,
  formatFileFolderPath,
  locationsEqual,
  normalizeRelDir,
  parseLocationFromSearch,
  resolveFolderView,
  serializeLocationToSearch,
  type FolderLocation,
} from './folders';
import {
  loadSortPreference,
  saveSortPreference,
  sortFiles,
  sortFolders,
  type SortMode,
  type SortPreference,
} from './sorting';
import { loadClientTheme, saveClientTheme } from './theme';
import {
  loadLocalWatched,
  loadStoredUsername,
  mergeWatchedRecords,
  saveLocalWatched,
  saveStoredUsername,
} from './watched';

export function ClientApp() {
  const [evaTheme, setEvaTheme] = useState<EvaTheme>(() => loadClientTheme());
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
  const [sortPref, setSortPref] = useState<SortPreference>(() => loadSortPreference());
  const sortMode = sortPref.mode;
  const sortDirection = sortPref.direction;
  const [shuffleSeed, setShuffleSeed] = useState<number>(1);
  const [folderLocation, setFolderLocation] = useState<FolderLocation>(() =>
    typeof window !== 'undefined'
      ? parseLocationFromSearch(window.location.search)
      : ALL_SHARES_LOCATION,
  );

  const [activeFile, setActiveFile] = useState<FileItem | null>(null);
  const [requestDrawerOpen, setRequestDrawerOpen] = useState(false);
  const [downloadTasks, setDownloadTasks] = useState<DownloadTask[]>([]);

  const handleThemeChange = useCallback((next: EvaTheme) => {
    setEvaTheme(next);
    saveClientTheme(next);
  }, []);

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

  // Keep folder navigation synced with browser Back/Forward history buttons.
  useEffect(() => {
    if (typeof window === 'undefined') {
      return;
    }
    const onPopState = () => {
      setFolderLocation(parseLocationFromSearch(window.location.search));
    };
    window.addEventListener('popstate', onPopState);
    return () => window.removeEventListener('popstate', onPopState);
  }, []);

  const handleNavigateFolder = useCallback((next: FolderLocation) => {
    const normalized: FolderLocation = {
      rootId: next.rootId,
      relDir: normalizeRelDir(next.relDir),
    };
    setFolderLocation(normalized);
    if (typeof window !== 'undefined') {
      const nextSearch = serializeLocationToSearch(normalized, window.location.search);
      if (nextSearch !== window.location.search) {
        window.history.pushState(
          null,
          '',
          `${window.location.pathname}${nextSearch}${window.location.hash}`,
        );
      }
    }
  }, []);

  const handleSelectSort = useCallback((mode: SortMode) => {
    setSortPref((prev) => {
      let next: SortPreference;
      if (mode === prev.mode && mode !== 'random') {
        next = { mode, direction: prev.direction === 'desc' ? 'asc' : 'desc' };
      } else if (mode === 'name' || mode === 'watched') {
        next = { mode, direction: 'asc' };
      } else {
        next = { mode, direction: 'desc' };
      }
      saveSortPreference(next);
      return next;
    });
  }, []);

  const handleShuffle = useCallback(() => {
    setSortPref((prev) => {
      const next: SortPreference = { mode: 'random', direction: prev.direction };
      saveSortPreference(next);
      return next;
    });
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

  const trimmedQuery = query.trim();
  const isSearching = trimmedQuery !== '';

  const folderView = useMemo(
    () => resolveFolderView(files, folderLocation, watchedMap),
    [files, folderLocation, watchedMap],
  );

  // If a bookmarked or active folder was deleted on the Host, normalize URL smoothly without clobbering initial boot.
  useEffect(() => {
    if (loading || files.length === 0) {
      return;
    }
    if (!locationsEqual(folderLocation, folderView.effectiveLocation)) {
      setFolderLocation(folderView.effectiveLocation);
      if (typeof window !== 'undefined') {
        const nextSearch = serializeLocationToSearch(
          folderView.effectiveLocation,
          window.location.search,
        );
        if (nextSearch !== window.location.search) {
          window.history.replaceState(
            null,
            '',
            `${window.location.pathname}${nextSearch}${window.location.hash}`,
          );
        }
      }
    }
  }, [loading, files.length, folderLocation, folderView.effectiveLocation]);

  const visibleFolders = useMemo(() => {
    if (isSearching) {
      return [];
    }
    return sortFolders(folderView.folders, sortMode, sortDirection, shuffleSeed);
  }, [isSearching, folderView.folders, sortMode, sortDirection, shuffleSeed]);

  const visibleFiles = useMemo(() => {
    if (isSearching) {
      const q = trimmedQuery.toLowerCase();
      const filtered = files.filter((f) => {
        if (f.name.toLowerCase().includes(q)) {
          return true;
        }
        const folderPath = formatFileFolderPath(
          f,
          folderView.hasMultipleRoots,
          folderView.rootDisplayNames,
        );
        return folderPath.toLowerCase().includes(q);
      });
      return sortFiles(filtered, sortMode, sortDirection, watchedMap, shuffleSeed);
    }
    return sortFiles(folderView.files, sortMode, sortDirection, watchedMap, shuffleSeed);
  }, [
    isSearching,
    trimmedQuery,
    files,
    folderView.files,
    folderView.hasMultipleRoots,
    folderView.rootDisplayNames,
    sortMode,
    sortDirection,
    watchedMap,
    shuffleSeed,
  ]);

  const toolbarCountLabel = useMemo(() => {
    if (isSearching) {
      return `${visibleFiles.length} of ${files.length} ${files.length === 1 ? 'file' : 'files'}`;
    }
    const parts: string[] = [];
    if (visibleFolders.length > 0) {
      parts.push(`${visibleFolders.length} ${visibleFolders.length === 1 ? 'folder' : 'folders'}`);
    }
    if (visibleFiles.length > 0 || visibleFolders.length === 0) {
      parts.push(`${visibleFiles.length} ${visibleFiles.length === 1 ? 'file' : 'files'}`);
    }
    return parts.join(' · ');
  }, [isSearching, visibleFolders.length, visibleFiles.length, files.length]);

  const activeFileFolderLabel = useMemo(() => {
    if (!activeFile) {
      return undefined;
    }
    return formatFileFolderPath(
      activeFile,
      folderView.hasMultipleRoots,
      folderView.rootDisplayNames,
    );
  }, [activeFile, folderView.hasMultipleRoots, folderView.rootDisplayNames]);

  const pausedAuthCount = downloadTasks.filter((t) => t.status === 'paused_auth').length;
  const hostOnline = connection !== 'offline';

  if (!authChecked) {
    return (
      <EvaShell theme={evaTheme}>
        <div className="hs-app">
          <main className="hs-main hs-boot-main">
            <div className="hs-empty-state" role="status">
              <span className="hs-state-jp" aria-hidden="true">
                接続待機
              </span>
              <p className="hs-state-title">INITIALIZING HOST CONNECTION...</p>
            </div>
          </main>
        </div>
      </EvaShell>
    );
  }

  return (
    <EvaShell theme={evaTheme}>
      <div className="hs-app">
        {!authenticated ? (
          <LoginGate
            domain={domain}
            mode={authMode}
            initialUsername={username}
            notice={authNotice}
            pausedDownloadCount={pausedAuthCount}
            theme={evaTheme}
            onThemeChange={handleThemeChange}
            onAuthenticated={handleAuthenticated}
          />
        ) : (
          <>
            <HeaderBar
              domain={domain}
              connection={connection}
              retryAttempt={retryAttempt}
              username={username}
              theme={evaTheme}
              onThemeChange={handleThemeChange}
              onOpenRequestDrawer={() => setRequestDrawerOpen(true)}
              onLogout={() => void handleLogout()}
            />

            <main className="hs-main">
              {connection === 'offline' && downloadTasks.length === 0 && (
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
                      The Host is currently unreachable. Reconnecting automatically via heartbeat...
                    </p>
                  </div>
                </div>
              )}

              <Toolbar
                query={query}
                onQueryChange={setQuery}
                sortMode={sortMode}
                sortDirection={sortDirection}
                onSelectSort={handleSelectSort}
                onShuffle={handleShuffle}
                countLabel={toolbarCountLabel}
              />

              {!loading && files.length > 0 && (
                <BreadcrumbBar
                  breadcrumbs={folderView.breadcrumbs}
                  parentLocation={folderView.parentLocation}
                  onNavigate={(loc) => {
                    if (query) {
                      setQuery('');
                    }
                    handleNavigateFolder(loc);
                  }}
                />
              )}

              {isSearching && !loading && files.length > 0 && (
                <div className="hs-search-scope-bar" role="status">
                  <span>
                    SEARCHING ALL SHARED FOLDERS FOR <strong>&ldquo;{trimmedQuery}&rdquo;</strong>
                  </span>
                  <button
                    type="button"
                    className="eu-btn hs-btn-sm"
                    onClick={() => setQuery('')}
                  >
                    Clear Search
                  </button>
                </div>
              )}

              {loading ? (
                <div className="hs-empty-state" role="status">
                  <span className="hs-state-jp" aria-hidden="true">
                    読込中
                  </span>
                  <p className="hs-state-title">LOADING SHARED CATALOG...</p>
                </div>
              ) : loadError && files.length === 0 ? (
                <div className="hs-empty-state hs-empty-error" role="alert">
                  <span className="hs-state-jp" aria-hidden="true">
                    接続異常
                  </span>
                  <p className="hs-state-title">{loadError}</p>
                  <button
                    type="button"
                    className="eu-btn hs-btn-md"
                    data-variant="primary"
                    onClick={() => void refreshCatalog()}
                  >
                    Retry Connection
                  </button>
                </div>
              ) : visibleFolders.length === 0 && visibleFiles.length === 0 ? (
                <div className="hs-empty-state">
                  <span className="hs-state-jp" aria-hidden="true">
                    媒体不在
                  </span>
                  <p className="hs-state-title">
                    {files.length === 0
                      ? 'No shared files are currently available on this Host.'
                      : 'No files match your filter.'}
                  </p>
                </div>
              ) : (
                <section className="hs-grid" aria-label="Shared folders and files">
                  {visibleFolders.map((folder) => (
                    <FolderCard
                      key={folder.key}
                      folder={folder}
                      onOpen={handleNavigateFolder}
                    />
                  ))}
                  {visibleFiles.map((file) => {
                    const badge = isSearching
                      ? formatFileFolderPath(
                          file,
                          folderView.hasMultipleRoots,
                          folderView.rootDisplayNames,
                        )
                      : undefined;
                    return (
                      <FileCard
                        key={file.id}
                        file={file}
                        watched={watchedMap[file.id]}
                        downloadTask={downloadByFileId.get(file.id)}
                        folderBadge={badge}
                        onOpenFolder={
                          isSearching
                            ? () => {
                                setQuery('');
                                const relDir = normalizeRelDir(file.rel_dir);
                                const target: FolderLocation =
                                  !folderView.hasMultipleRoots && relDir === ''
                                    ? ALL_SHARES_LOCATION
                                    : { rootId: file.root_id ?? null, relDir };
                                handleNavigateFolder(target);
                              }
                            : undefined
                        }
                        hostOnline={hostOnline}
                        onOpen={setActiveFile}
                        onDownload={handleStartDownload}
                        onSaveReady={handleSaveReady}
                        onToggleWatched={handleToggleWatched}
                      />
                    );
                  })}
                </section>
              )}
            </main>

            {activeFile && (
              <MediaModal
                file={activeFile}
                folderLabel={activeFileFolderLabel}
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
    </EvaShell>
  );
}
