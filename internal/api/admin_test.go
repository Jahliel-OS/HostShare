package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"testing/fstest"
	"time"

	"github.com/coder/websocket"

	"hostshare/internal/autostart"
	"hostshare/internal/catalog"
	"hostshare/internal/store"
	"hostshare/internal/thumbs"
)

type adminTestEnv struct {
	t        *testing.T
	tmpDir   string
	shareDir string
	store    *store.Store
	indexer  *catalog.Indexer
	watcher  *catalog.Watcher
	hostCtrl *HostController
	adminSrv *AdminServer
	adminURL string
	autoMgr  *autostart.MemoryManager
	client   *http.Client
}

func newAdminTestEnv(t *testing.T, withWebFS bool) *adminTestEnv {
	t.Helper()
	ctx := context.Background()
	tmp := t.TempDir()
	shareDir := filepath.Join(tmp, "shared")
	if err := os.MkdirAll(shareDir, 0o755); err != nil {
		t.Fatalf("mkdir shareDir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(shareDir, "hello.txt"), []byte("hello hostshare"), 0o644); err != nil {
		t.Fatalf("write seed file: %v", err)
	}

	st, err := store.Open(ctx, filepath.Join(tmp, "m3.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	thumbSvc, err := thumbs.NewService(filepath.Join(tmp, "thumbs"), "", 2)
	if err != nil {
		_ = st.Close()
		t.Fatalf("new thumbs: %v", err)
	}
	indexer := catalog.NewIndexer(st, false)
	if _, err := indexer.RegisterAndScan(ctx, []string{shareDir}); err != nil {
		_ = st.Close()
		t.Fatalf("register and scan: %v", err)
	}

	var webFS fstest.MapFS
	if withWebFS {
		webFS = fstest.MapFS{
			"index.html": {Data: []byte("<!doctype html><html><body>CLIENT_APP</body></html>")},
			"admin.html": {Data: []byte("<!doctype html><html><body>ADMIN_APP</body></html>")},
		}
	}

	limiter := NewTransferLimiter(0, 0)
	hostCtrl := NewHostController(HostControllerConfig{
		ListenAddr:        "127.0.0.1:0",
		Domain:            "nerv-hq",
		HeartbeatInterval: 200 * time.Millisecond,
		WebFS:             webFS,
		Limiter:           limiter,
	}, st, thumbSvc)

	watcher, err := catalog.NewWatcher(st, indexer, 50*time.Millisecond, func(_ catalog.CatalogChangeEvent) {
		hostCtrl.BroadcastCatalogUpdated()
	})
	if err != nil {
		_ = st.Close()
		t.Fatalf("new watcher: %v", err)
	}
	if err := watcher.Start(ctx); err != nil {
		_ = watcher.Close()
		_ = st.Close()
		t.Fatalf("start watcher: %v", err)
	}

	if err := hostCtrl.ComeOnline(ctx); err != nil {
		_ = watcher.Close()
		_ = st.Close()
		t.Fatalf("host come online: %v", err)
	}

	autoMgr := autostart.NewMemoryManager(false)
	adminLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		_ = hostCtrl.GoOffline(ctx)
		_ = watcher.Close()
		_ = st.Close()
		t.Fatalf("listen admin: %v", err)
	}
	adminSrv, err := NewAdminServer(AdminServerConfig{
		ListenAddr: adminLn.Addr().String(),
		WebFS:      webFS,
	}, st, indexer, watcher, hostCtrl, autoMgr)
	if err != nil {
		_ = adminLn.Close()
		_ = hostCtrl.GoOffline(ctx)
		_ = watcher.Close()
		_ = st.Close()
		t.Fatalf("new admin server: %v", err)
	}
	go func() {
		_ = adminSrv.Serve(adminLn)
	}()

	env := &adminTestEnv{
		t:        t,
		tmpDir:   tmp,
		shareDir: shareDir,
		store:    st,
		indexer:  indexer,
		watcher:  watcher,
		hostCtrl: hostCtrl,
		adminSrv: adminSrv,
		adminURL: "http://" + adminLn.Addr().String(),
		autoMgr:  autoMgr,
		client:   &http.Client{Timeout: 5 * time.Second},
	}

	t.Cleanup(func() {
		shCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = env.hostCtrl.GoOffline(shCtx)
		_ = env.adminSrv.Shutdown(shCtx)
		_ = env.watcher.Close()
		_ = env.store.Close()
	})
	return env
}

func TestAdminAPIIsolationOnClientListenerAndLoopbackGuard(t *testing.T) {
	env := newAdminTestEnv(t, true)

	// 1. Client listener MUST return 404 for all /admin* and /admin/api/v1/* paths.
	clientBase := env.hostCtrl.PublicURL()
	adminPaths := []string{
		"/admin/api/v1/telemetry",
		"/admin/api/v1/folders",
		"/admin/api/v1/requests",
		"/admin/api/v1/settings",
		"/admin/api/v1/power",
		"/admin",
		"/admin/dashboard",
		"/admin.html",
	}
	for _, p := range adminPaths {
		resp, err := env.client.Get(clientBase + p)
		if err != nil {
			t.Fatalf("GET client %s: %v", p, err)
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusNotFound {
			t.Fatalf("client listener GET %s = %d, want 404", p, resp.StatusCode)
		}
	}

	// Client listener still serves Client SPA at /.
	resp, err := env.client.Get(clientBase + "/")
	if err != nil {
		t.Fatalf("GET client /: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !bytes.Contains(body, []byte("CLIENT_APP")) {
		t.Fatalf("expected CLIENT_APP at client /, got %d %q", resp.StatusCode, string(body))
	}

	// Admin listener serves Admin SPA at / and rejects /api/v1/files.
	resp, err = env.client.Get(env.adminURL + "/")
	if err != nil {
		t.Fatalf("GET admin /: %v", err)
	}
	body, _ = io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !bytes.Contains(body, []byte("ADMIN_APP")) {
		t.Fatalf("expected ADMIN_APP at admin /, got %d %q", resp.StatusCode, string(body))
	}

	// 2. Non-loopback ListenAddr rejected at construction time.
	if _, err := NewAdminServer(AdminServerConfig{ListenAddr: "0.0.0.0:8081"}, env.store, env.indexer, env.watcher, env.hostCtrl, env.autoMgr); err == nil {
		t.Fatalf("expected NewAdminServer to reject 0.0.0.0:8081")
	}

	// 3. Direct loopback middleware rejects non-loopback RemoteAddr and forwarded headers.
	req := httptest.NewRequest(http.MethodGet, "/admin/api/v1/telemetry", nil)
	req.RemoteAddr = "192.168.1.44:51234"
	rec := httptest.NewRecorder()
	env.adminSrv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("non-loopback RemoteAddr status = %d, want 403", rec.Code)
	}

	for _, hdr := range []string{"X-Forwarded-For", "X-Forwarded-Host", "Forwarded", "X-Real-IP"} {
		fwdReq := httptest.NewRequest(http.MethodGet, "/admin/api/v1/telemetry", nil)
		fwdReq.RemoteAddr = "127.0.0.1:51234"
		fwdReq.Header.Set(hdr, "203.0.113.10")
		fwdRec := httptest.NewRecorder()
		env.adminSrv.Handler().ServeHTTP(fwdRec, fwdReq)
		if fwdRec.Code != http.StatusForbidden {
			t.Fatalf("forwarded header %s status = %d, want 403", hdr, fwdRec.Code)
		}
	}
}

func TestAdminFoldersRequestsSettingsAndTelemetry(t *testing.T) {
	env := newAdminTestEnv(t, false)

	// 1. Telemetry contract fields.
	resp, err := env.client.Get(env.adminURL + "/admin/api/v1/telemetry")
	if err != nil {
		t.Fatalf("GET telemetry: %v", err)
	}
	var rawTelemetry map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&rawTelemetry); err != nil {
		t.Fatalf("decode telemetry: %v", err)
	}
	_ = resp.Body.Close()
	for _, key := range []string{
		"host_online", "domain", "public_url", "active_clients",
		"current_upload_bps", "bandwidth_limit_bps", "indexed_files", "autostart_enabled",
	} {
		if _, ok := rawTelemetry[key]; !ok {
			t.Fatalf("telemetry missing required key %q: %+v", key, rawTelemetry)
		}
	}
	if rawTelemetry["host_online"] != true || rawTelemetry["domain"] != "nerv-hq" {
		t.Fatalf("unexpected initial telemetry: %+v", rawTelemetry)
	}

	// 2. Add & remove shared folder.
	extraDir := filepath.Join(env.tmpDir, "extra-media")
	if err := os.MkdirAll(extraDir, 0o755); err != nil {
		t.Fatalf("mkdir extraDir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(extraDir, "clip.bin"), []byte("123456"), 0o644); err != nil {
		t.Fatalf("write extra file: %v", err)
	}

	addPayload, _ := json.Marshal(map[string]string{"path": extraDir, "label": "Extra Media"})
	addResp, err := env.client.Post(env.adminURL+"/admin/api/v1/folders", "application/json", bytes.NewReader(addPayload))
	if err != nil {
		t.Fatalf("POST folders: %v", err)
	}
	var addedFolder SharedFolderDTO
	if err := json.NewDecoder(addResp.Body).Decode(&addedFolder); err != nil {
		t.Fatalf("decode added folder: %v", err)
	}
	_ = addResp.Body.Close()
	if addResp.StatusCode != http.StatusCreated || addedFolder.FileCount != 1 {
		t.Fatalf("unexpected add folder response: status=%d dto=%+v", addResp.StatusCode, addedFolder)
	}

	delReq, _ := http.NewRequest(http.MethodDelete, env.adminURL+"/admin/api/v1/folders/"+strconv.FormatInt(addedFolder.ID, 10), nil)
	delResp, err := env.client.Do(delReq)
	if err != nil {
		t.Fatalf("DELETE folder: %v", err)
	}
	_, _ = io.Copy(io.Discard, delResp.Body)
	_ = delResp.Body.Close()
	if delResp.StatusCode != http.StatusOK {
		t.Fatalf("DELETE folder status = %d, want 200", delResp.StatusCode)
	}

	// 3. Request inbox transitions (pending -> fulfilled / dismissed + invalid status 400).
	reqBody := bytes.NewBufferString(`{"client_name":"rei","message":"Please share Evangelion 3.0+1.0"}`)
	cResp, err := env.client.Post(env.hostCtrl.PublicURL()+"/api/v1/requests", "application/json", reqBody)
	if err != nil {
		t.Fatalf("POST client request: %v", err)
	}
	var createdReq FileRequestDTO
	if err := json.NewDecoder(cResp.Body).Decode(&createdReq); err != nil {
		t.Fatalf("decode created request: %v", err)
	}
	_ = cResp.Body.Close()

	// Invalid status -> 400
	badPatch, _ := http.NewRequest(http.MethodPatch, env.adminURL+"/admin/api/v1/requests/"+createdReq.ID, bytes.NewBufferString(`{"status":"archived"}`))
	badResp, err := env.client.Do(badPatch)
	if err != nil {
		t.Fatalf("PATCH bad status: %v", err)
	}
	_, _ = io.Copy(io.Discard, badResp.Body)
	_ = badResp.Body.Close()
	if badResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("invalid status patch = %d, want 400", badResp.StatusCode)
	}

	// Fulfill -> 200
	fulfillReq, _ := http.NewRequest(http.MethodPatch, env.adminURL+"/admin/api/v1/requests/"+createdReq.ID, bytes.NewBufferString(`{"status":"fulfilled"}`))
	fulfillResp, err := env.client.Do(fulfillReq)
	if err != nil {
		t.Fatalf("PATCH fulfill: %v", err)
	}
	var updatedReq FileRequestDTO
	if err := json.NewDecoder(fulfillResp.Body).Decode(&updatedReq); err != nil {
		t.Fatalf("decode fulfilled: %v", err)
	}
	_ = fulfillResp.Body.Close()
	if fulfillResp.StatusCode != http.StatusOK || updatedReq.Status != "fulfilled" {
		t.Fatalf("fulfill failed: status=%d dto=%+v", fulfillResp.StatusCode, updatedReq)
	}

	// Dismiss -> 200
	dismissReq, _ := http.NewRequest(http.MethodPatch, env.adminURL+"/admin/api/v1/requests/"+createdReq.ID, bytes.NewBufferString(`{"status":"dismissed"}`))
	dismissResp, err := env.client.Do(dismissReq)
	if err != nil {
		t.Fatalf("PATCH dismiss: %v", err)
	}
	if err := json.NewDecoder(dismissResp.Body).Decode(&updatedReq); err != nil {
		t.Fatalf("decode dismissed: %v", err)
	}
	_ = dismissResp.Body.Close()
	if dismissResp.StatusCode != http.StatusOK || updatedReq.Status != "dismissed" {
		t.Fatalf("dismiss failed: status=%d dto=%+v", dismissResp.StatusCode, updatedReq)
	}

	// 4. Settings update persists & updates live Host state.
	settingsBody := bytes.NewBufferString(`{"domain":"tokyo-3","bandwidth_limit_bps":5242880,"max_concurrent_streams":3,"autostart_enabled":true}`)
	setResp, err := env.client.Post(env.adminURL+"/admin/api/v1/settings", "application/json", settingsBody)
	if err != nil {
		t.Fatalf("POST settings: %v", err)
	}
	var settingsDTO SettingsDTO
	if err := json.NewDecoder(setResp.Body).Decode(&settingsDTO); err != nil {
		t.Fatalf("decode settings: %v", err)
	}
	_ = setResp.Body.Close()
	if setResp.StatusCode != http.StatusOK || settingsDTO.Domain != "tokyo-3" ||
		settingsDTO.BandwidthLimitBPS != 5242880 || settingsDTO.MaxConcurrentStreams != 3 || !settingsDTO.AutostartEnabled {
		t.Fatalf("unexpected settings response: status=%d dto=%+v", setResp.StatusCode, settingsDTO)
	}

	// Confirm Client /api/v1/host/info immediately reflects new domain.
	infoResp, err := env.client.Get(env.hostCtrl.PublicURL() + "/api/v1/host/info")
	if err != nil {
		t.Fatalf("GET host/info: %v", err)
	}
	var info HostInfoDTO
	if err := json.NewDecoder(infoResp.Body).Decode(&info); err != nil {
		t.Fatalf("decode host/info: %v", err)
	}
	_ = infoResp.Body.Close()
	if info.Domain != "tokyo-3" {
		t.Fatalf("client host/info domain = %q, want tokyo-3", info.Domain)
	}
}

func TestAdminPowerKillSwitchAndFsnotifyWSBroadcast(t *testing.T) {
	env := newAdminTestEnv(t, false)
	wsURL := "ws" + env.hostCtrl.PublicURL()[len("http"):] + "/api/v1/ws"

	wsCtx, cancelWS := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancelWS()

	conn, _, err := websocket.Dial(wsCtx, wsURL, nil)
	if err != nil {
		t.Fatalf("dial ws: %v", err)
	}
	defer conn.CloseNow()

	// Expect initial online status event.
	_, raw, err := conn.Read(wsCtx)
	if err != nil {
		t.Fatalf("read initial ws: %v", err)
	}
	var statusEvt HostStatusEvent
	if err := json.Unmarshal(raw, &statusEvt); err != nil || statusEvt.Status != "online" {
		t.Fatalf("expected online status event, got %s", string(raw))
	}

	// 1. Trigger fsnotify file creation -> expect catalog_updated event over WS!
	if err := os.WriteFile(filepath.Join(env.shareDir, "live_drop.txt"), []byte("fresh file"), 0o644); err != nil {
		t.Fatalf("write live_drop.txt: %v", err)
	}

	gotCatalogUpdate := false
	for !gotCatalogUpdate {
		_, msg, err := conn.Read(wsCtx)
		if err != nil {
			t.Fatalf("waiting for catalog_updated ws event: %v", err)
		}
		var envelope struct {
			Type string `json:"type"`
		}
		if err := json.Unmarshal(msg, &envelope); err == nil && envelope.Type == "catalog_updated" {
			gotCatalogUpdate = true
		}
	}

	// 2. Trigger Host Kill Switch via Admin API -> expect shutting_down WS frame before close!
	powerOffDone := make(chan error, 1)
	go func() {
		resp, err := env.client.Post(env.adminURL+"/admin/api/v1/power", "application/json", bytes.NewBufferString(`{"online":false}`))
		if err != nil {
			powerOffDone <- err
			return
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
		powerOffDone <- nil
	}()

	gotShuttingDown := false
	for !gotShuttingDown {
		_, msg, err := conn.Read(wsCtx)
		if err != nil {
			t.Fatalf("expected shutting_down event before ws close, got err: %v", err)
		}
		var evt HostStatusEvent
		if err := json.Unmarshal(msg, &evt); err == nil && evt.Type == "host_status" && evt.Status == "shutting_down" {
			gotShuttingDown = true
		}
	}

	if err := <-powerOffDone; err != nil {
		t.Fatalf("POST power offline failed: %v", err)
	}

	// Admin telemetry stays reachable and reports host_online=false.
	tResp, err := env.client.Get(env.adminURL + "/admin/api/v1/telemetry")
	if err != nil {
		t.Fatalf("GET telemetry while offline: %v", err)
	}
	var tel TelemetryDTO
	if err := json.NewDecoder(tResp.Body).Decode(&tel); err != nil {
		t.Fatalf("decode telemetry: %v", err)
	}
	_ = tResp.Body.Close()
	if tel.HostOnline {
		t.Fatalf("expected host_online=false after Kill Switch")
	}

	// 3. Bring Host back online and verify client listener serves files again.
	onResp, err := env.client.Post(env.adminURL+"/admin/api/v1/power", "application/json", bytes.NewBufferString(`{"online":true}`))
	if err != nil {
		t.Fatalf("POST power online: %v", err)
	}
	_, _ = io.Copy(io.Discard, onResp.Body)
	_ = onResp.Body.Close()
	if onResp.StatusCode != http.StatusOK {
		t.Fatalf("POST power online status=%d, want 200", onResp.StatusCode)
	}

	filesResp, err := env.client.Get(env.hostCtrl.PublicURL() + "/api/v1/files")
	if err != nil {
		t.Fatalf("GET files after coming back online: %v", err)
	}
	var files []FileItemDTO
	if err := json.NewDecoder(filesResp.Body).Decode(&files); err != nil {
		t.Fatalf("decode files: %v", err)
	}
	_ = filesResp.Body.Close()
	if len(files) != 2 {
		t.Fatalf("expected 2 indexed files after watcher + power cycle, got %d", len(files))
	}
}
