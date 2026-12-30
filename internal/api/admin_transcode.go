package api

import (
	"context"
	"net/http"
	"runtime"

	"hostshare/internal/media"
	"hostshare/internal/media/hwaccel"
)

// SettingKeyTranscodeHWAccel persists the Host's preferred Tier 3 hardware acceleration mode in SQLite.
const SettingKeyTranscodeHWAccel = "transcode_hwaccel"

type updateTranscodePayload struct {
	Mode string `json:"mode"`
}

func (a *AdminServer) currentTranscodeStatus(ctx context.Context) media.TranscodeStatus {
	if a.media != nil {
		return a.media.TranscodeStatus()
	}

	mode := hwaccel.ModeAuto
	if a.store != nil {
		if raw, found, err := a.store.GetSetting(ctx, SettingKeyTranscodeHWAccel); err == nil && found {
			if parsed, ok := hwaccel.ParseMode(raw); ok {
				mode = parsed
			}
		}
	}
	return media.TranscodeStatus{
		Mode:             mode,
		EffectiveEncoder: hwaccel.EncoderLibx264,
		UsingGPUDefault:  false,
		Probe: hwaccel.ProbeReport{
			OS:              runtime.GOOS,
			FFmpegAvailable: false,
			SelectedAuto:    hwaccel.EncoderLibx264,
			Encoders:        []hwaccel.ProbeStatus{},
		},
		ActiveSessions: []media.ActiveSessionInfo{},
	}
}

func (a *AdminServer) applyTranscodeMode(ctx context.Context, raw string) (hwaccel.Mode, bool, error) {
	mode, ok := hwaccel.ParseMode(raw)
	if !ok {
		return "", false, nil
	}
	if err := a.store.SetSetting(ctx, SettingKeyTranscodeHWAccel, string(mode)); err != nil {
		return "", true, err
	}
	if a.media != nil {
		if err := a.media.SetHWAccelMode(mode); err != nil {
			return "", true, err
		}
	}
	return mode, true, nil
}

func (a *AdminServer) handleGetTranscode(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, a.currentTranscodeStatus(r.Context()))
}

func (a *AdminServer) handleUpdateTranscode(w http.ResponseWriter, r *http.Request) {
	var payload updateTranscodePayload
	if !decodeAdminJSON(w, r, &payload) {
		return
	}

	_, valid, err := a.applyTranscodeMode(r.Context(), payload.Mode)
	if !valid {
		writeError(
			w,
			http.StatusBadRequest,
			"invalid_hwaccel_mode",
			"mode must be auto, cpu, nvenc, qsv, videotoolbox, or vaapi",
		)
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "store_error", "failed to persist hardware acceleration setting")
		return
	}

	if a.onSettingsChange != nil {
		a.onSettingsChange()
	}

	writeJSON(w, http.StatusOK, a.currentTranscodeStatus(r.Context()))
}

func (a *AdminServer) handleProbeTranscode(w http.ResponseWriter, r *http.Request) {
	if a.media == nil {
		writeJSON(w, http.StatusOK, a.currentTranscodeStatus(r.Context()))
		return
	}
	status := a.media.ReprobeHardware(r.Context())
	writeJSON(w, http.StatusOK, status)
}
