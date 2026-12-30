package hwaccel

import "strings"

// DefaultVAAPIDevice is the standard Linux DRM render node for VAAPI encoding.
const DefaultVAAPIDevice = "/dev/dri/renderD128"

// Mode represents the user-configured hardware acceleration preference persisted in SQLite.
type Mode string

const (
	ModeAuto         Mode = "auto"
	ModeCPU          Mode = "cpu"
	ModeNVENC        Mode = "nvenc"
	ModeQSV          Mode = "qsv"
	ModeVideoToolbox Mode = "videotoolbox"
	ModeVAAPI        Mode = "vaapi"
)

// EncoderID identifies an FFmpeg H.264 video encoder backend.
type EncoderID string

const (
	EncoderNVENC        EncoderID = "h264_nvenc"
	EncoderQSV          EncoderID = "h264_qsv"
	EncoderVideoToolbox EncoderID = "h264_videotoolbox"
	EncoderVAAPI        EncoderID = "h264_vaapi"
	EncoderLibx264      EncoderID = "libx264"
)

// ParseMode validates and normalizes a transcode_hwaccel mode value.
func ParseMode(raw string) (Mode, bool) {
	switch Mode(strings.ToLower(strings.TrimSpace(raw))) {
	case "", ModeAuto:
		return ModeAuto, true
	case ModeCPU:
		return ModeCPU, true
	case ModeNVENC:
		return ModeNVENC, true
	case ModeQSV:
		return ModeQSV, true
	case ModeVideoToolbox:
		return ModeVideoToolbox, true
	case ModeVAAPI:
		return ModeVAAPI, true
	default:
		return "", false
	}
}

// EncoderForMode maps a specific Mode to its FFmpeg EncoderID.
func EncoderForMode(mode Mode) EncoderID {
	switch mode {
	case ModeNVENC:
		return EncoderNVENC
	case ModeQSV:
		return EncoderQSV
	case ModeVideoToolbox:
		return EncoderVideoToolbox
	case ModeVAAPI:
		return EncoderVAAPI
	default:
		return EncoderLibx264
	}
}

// ModeForEncoder maps an FFmpeg EncoderID back to its Mode key.
func ModeForEncoder(id EncoderID) Mode {
	switch id {
	case EncoderNVENC:
		return ModeNVENC
	case EncoderQSV:
		return ModeQSV
	case EncoderVideoToolbox:
		return ModeVideoToolbox
	case EncoderVAAPI:
		return ModeVAAPI
	default:
		return ModeCPU
	}
}

// LabelForEncoder returns a human-readable display label for the Admin Console.
func LabelForEncoder(id EncoderID) string {
	switch id {
	case EncoderNVENC:
		return "NVIDIA NVENC"
	case EncoderQSV:
		return "Intel Quick Sync"
	case EncoderVideoToolbox:
		return "Apple VideoToolbox"
	case EncoderVAAPI:
		return "Linux VAAPI"
	default:
		return "CPU (libx264)"
	}
}

// IsHardwareEncoder reports whether the encoder uses GPU hardware acceleration.
func IsHardwareEncoder(id EncoderID) bool {
	return id != "" && id != EncoderLibx264
}

// CandidatesForOS returns the ordered hardware encoder priority list for a target GOOS.
// CPU libx264 is always the implicit universal fallback.
func CandidatesForOS(goos string) []Mode {
	switch strings.ToLower(strings.TrimSpace(goos)) {
	case "windows":
		return []Mode{ModeNVENC, ModeQSV}
	case "darwin":
		return []Mode{ModeVideoToolbox}
	case "linux":
		return []Mode{ModeNVENC, ModeQSV, ModeVAAPI}
	default:
		return nil
	}
}

// ProbeStatus reports runtime probe availability for a single encoder candidate.
type ProbeStatus struct {
	ID        EncoderID `json:"id"`
	Mode      Mode      `json:"mode"`
	Label     string    `json:"label"`
	Available bool      `json:"available"`
	Reason    string    `json:"reason,omitempty"`
}

// ProbeReport captures cached hardware encoder probe capabilities for the Host.
type ProbeReport struct {
	OS              string        `json:"os"`
	ProbedAt        string        `json:"probed_at,omitempty"`
	Probing         bool          `json:"probing"`
	FFmpegAvailable bool          `json:"ffmpeg_available"`
	SelectedAuto    EncoderID     `json:"selected_auto"`
	Encoders        []ProbeStatus `json:"encoders"`
}
