package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"hostshare/internal/media"
	"hostshare/internal/media/hwaccel"
)

type staticProbeRunner struct {
	available map[string]bool
}

func (r staticProbeRunner) Run(_ context.Context, _ string, args []string) (string, error) {
	for i := 0; i+1 < len(args); i++ {
		if args[i] == "-c:v" {
			if r.available[args[i+1]] {
				return "", nil
			}
			return "unavailable", context.DeadlineExceeded
		}
	}
	return "unavailable", context.DeadlineExceeded
}

func TestAdminTranscodeSettingsPersistenceAndIsolation(t *testing.T) {
	env := newAdminTestEnv(t, false)

	prober := hwaccel.NewProber(hwaccel.ProberConfig{
		FFmpegPath: "/fake/ffmpeg",
		GOOS:       "windows",
		Runner:     staticProbeRunner{available: map[string]bool{"h264_nvenc": true}},
	})
	mediaSvc, err := media.NewService(media.Config{
		CacheDir:            filepath.Join(env.tmpDir, "media"),
		FFmpegPath:          "/fake/ffmpeg",
		Prober:              prober,
		DisableStartupProbe: true,
		Store:               env.store,
	})
	if err != nil {
		t.Fatalf("media.NewService: %v", err)
	}
	defer mediaSvc.Close()

	// Wire mediaSvc into the test admin server.
	env.adminSrv.media = mediaSvc

	// 1. Trigger manual hardware probe via loopback Admin API.
	probeResp, err := env.client.Post(env.adminURL+"/admin/api/v1/transcode/probe", "application/json", nil)
	if err != nil {
		t.Fatalf("POST /admin/api/v1/transcode/probe: %v", err)
	}
	defer probeResp.Body.Close()
	if probeResp.StatusCode != http.StatusOK {
		t.Fatalf("probe status = %d, want 200", probeResp.StatusCode)
	}
	var probed media.TranscodeStatus
	if err := json.NewDecoder(probeResp.Body).Decode(&probed); err != nil {
		t.Fatalf("decode probe response: %v", err)
	}
	if probed.Mode != hwaccel.ModeAuto || probed.EffectiveEncoder != hwaccel.EncoderNVENC || !probed.UsingGPUDefault {
		t.Fatalf("unexpected probed transcode status: %+v", probed)
	}

	// 2. Persist transcode_hwaccel=cpu via POST /admin/api/v1/transcode and verify SQLite storage.
	updateResp, err := env.client.Post(
		env.adminURL+"/admin/api/v1/transcode",
		"application/json",
		strings.NewReader(`{"mode":"cpu"}`),
	)
	if err != nil {
		t.Fatalf("POST /admin/api/v1/transcode: %v", err)
	}
	defer updateResp.Body.Close()
	if updateResp.StatusCode != http.StatusOK {
		t.Fatalf("update transcode status = %d, want 200", updateResp.StatusCode)
	}
	var updated media.TranscodeStatus
	if err := json.NewDecoder(updateResp.Body).Decode(&updated); err != nil {
		t.Fatalf("decode update response: %v", err)
	}
	if updated.Mode != hwaccel.ModeCPU || updated.EffectiveEncoder != hwaccel.EncoderLibx264 || updated.UsingGPUDefault {
		t.Fatalf("expected cpu mode after update, got %+v", updated)
	}

	saved, found, err := env.store.GetSetting(context.Background(), SettingKeyTranscodeHWAccel)
	if err != nil || !found || saved != "cpu" {
		t.Fatalf("SQLite setting %q = (%q, %v, %v), want (\"cpu\", true, nil)", SettingKeyTranscodeHWAccel, saved, found, err)
	}

	// 3. Also verify updating via /admin/api/v1/settings persists transcode_hwaccel=nvenc.
	setBody := bytes.NewBufferString(`{"transcode_hwaccel":"nvenc"}`)
	setResp, err := env.client.Post(env.adminURL+"/admin/api/v1/settings", "application/json", setBody)
	if err != nil {
		t.Fatalf("POST /admin/api/v1/settings: %v", err)
	}
	defer setResp.Body.Close()
	if setResp.StatusCode != http.StatusOK {
		t.Fatalf("settings update status = %d, want 200", setResp.StatusCode)
	}
	var settings SettingsDTO
	if err := json.NewDecoder(setResp.Body).Decode(&settings); err != nil {
		t.Fatalf("decode settings response: %v", err)
	}
	if settings.TranscodeHWAccel != "nvenc" {
		t.Fatalf("settings.TranscodeHWAccel = %q, want nvenc", settings.TranscodeHWAccel)
	}
	saved, found, err = env.store.GetSetting(context.Background(), SettingKeyTranscodeHWAccel)
	if err != nil || !found || saved != "nvenc" {
		t.Fatalf("SQLite setting after /settings update = (%q, %v, %v), want nvenc", saved, found, err)
	}

	// 4. Invalid mode must return 400.
	badResp, err := env.client.Post(
		env.adminURL+"/admin/api/v1/transcode",
		"application/json",
		strings.NewReader(`{"mode":"cuda_magic"}`),
	)
	if err != nil {
		t.Fatalf("POST invalid mode: %v", err)
	}
	badResp.Body.Close()
	if badResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("invalid mode status = %d, want 400", badResp.StatusCode)
	}

	// 5. Strict loopback isolation: reject forwarded requests on AdminServer and 404 on external client listener.
	fwdReq := httptest.NewRequest(http.MethodGet, "/admin/api/v1/transcode", nil)
	fwdReq.RemoteAddr = "127.0.0.1:54321"
	fwdReq.Header.Set("X-Forwarded-For", "203.0.113.10")
	fwdRec := httptest.NewRecorder()
	env.adminSrv.Handler().ServeHTTP(fwdRec, fwdReq)
	if fwdRec.Code != http.StatusForbidden {
		t.Fatalf("forwarded admin transcode status = %d, want 403", fwdRec.Code)
	}

	clientResp, err := env.client.Get(env.hostCtrl.PublicURL() + "/admin/api/v1/transcode")
	if err != nil {
		t.Fatalf("GET client /admin/api/v1/transcode: %v", err)
	}
	clientResp.Body.Close()
	if clientResp.StatusCode != http.StatusNotFound {
		t.Fatalf("client listener admin transcode status = %d, want 404", clientResp.StatusCode)
	}
}
