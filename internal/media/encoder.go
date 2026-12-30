package media

import (
	"strings"

	"hostshare/internal/media/hwaccel"
)

// VideoEncoder builds FFmpeg video encoding arguments for Tier 3 transcodes.
// All GPU encoders stay encode-only (CPU decode + CPU scale + CPU 8-bit conversion)
// so 10-bit inputs and downscaling never break hardware filter graphs.
type VideoEncoder interface {
	Name() string
	IsHardware() bool
	PreInputArgs() []string
	BuildVideoArgs(preset QualityPreset, probe ProbeResult) []string
}

type rateProfile struct {
	scaleFilter   string
	targetBitrate string
	maxRate       string
	bufSize       string
}

func qualityRateProfile(preset QualityPreset) rateProfile {
	switch preset {
	case Quality720p:
		return rateProfile{
			scaleFilter:   "scale=-2:min(720\\,ih)",
			targetBitrate: "2000k",
			maxRate:       "3000k",
			bufSize:       "6000k",
		}
	case Quality480p:
		return rateProfile{
			scaleFilter:   "scale=-2:min(480\\,ih)",
			targetBitrate: "1000k",
			maxRate:       "1500k",
			bufSize:       "3000k",
		}
	default:
		return rateProfile{
			targetBitrate: "4500k",
			maxRate:       "8000k",
			bufSize:       "16000k",
		}
	}
}

func composeVF(scaleFilter, formatFilter string) string {
	if scaleFilter == "" {
		return formatFilter
	}
	return scaleFilter + "," + formatFilter
}

// EncoderForID returns the typed VideoEncoder implementation for an FFmpeg EncoderID.
func EncoderForID(id hwaccel.EncoderID, vaapiDevice string) VideoEncoder {
	switch id {
	case hwaccel.EncoderNVENC:
		return NVENCEncoder{}
	case hwaccel.EncoderQSV:
		return QSVEncoder{}
	case hwaccel.EncoderVideoToolbox:
		return VideoToolboxEncoder{}
	case hwaccel.EncoderVAAPI:
		return VAAPIEncoder{Device: vaapiDevice}
	default:
		return Libx264Encoder{}
	}
}

// Libx264Encoder is the universal CPU H.264 encoder for Tier 3 HLS transcoding.
type Libx264Encoder struct{}

func (Libx264Encoder) Name() string           { return string(hwaccel.EncoderLibx264) }
func (Libx264Encoder) IsHardware() bool       { return false }
func (Libx264Encoder) PreInputArgs() []string { return nil }

func (Libx264Encoder) BuildVideoArgs(preset QualityPreset, _ ProbeResult) []string {
	rp := qualityRateProfile(preset)
	return []string{
		"-c:v", "libx264",
		"-preset", "veryfast",
		"-crf", "24",
		"-profile:v", "high",
		"-level", "4.1",
		"-pix_fmt", "yuv420p",
		"-g", "48",
		"-keyint_min", "48",
		"-sc_threshold", "0",
		"-vf", composeVF(rp.scaleFilter, "format=yuv420p"),
		"-maxrate", rp.maxRate,
		"-bufsize", rp.bufSize,
	}
}

// NVENCEncoder encodes 8-bit H.264 via NVIDIA NVENC while keeping decode/scaling on CPU.
type NVENCEncoder struct{}

func (NVENCEncoder) Name() string           { return string(hwaccel.EncoderNVENC) }
func (NVENCEncoder) IsHardware() bool       { return true }
func (NVENCEncoder) PreInputArgs() []string { return nil }

func (NVENCEncoder) BuildVideoArgs(preset QualityPreset, _ ProbeResult) []string {
	rp := qualityRateProfile(preset)
	return []string{
		"-c:v", "h264_nvenc",
		"-preset", "p4",
		"-rc", "vbr",
		"-cq", "24",
		"-b:v", "0",
		"-profile:v", "high",
		"-level", "4.1",
		"-pix_fmt", "yuv420p",
		"-g", "48",
		"-vf", composeVF(rp.scaleFilter, "format=yuv420p"),
		"-maxrate", rp.maxRate,
		"-bufsize", rp.bufSize,
	}
}

// QSVEncoder encodes 8-bit H.264 via Intel Quick Sync (NV12 software conversion on CPU).
type QSVEncoder struct{}

func (QSVEncoder) Name() string           { return string(hwaccel.EncoderQSV) }
func (QSVEncoder) IsHardware() bool       { return true }
func (QSVEncoder) PreInputArgs() []string { return nil }

func (QSVEncoder) BuildVideoArgs(preset QualityPreset, _ ProbeResult) []string {
	rp := qualityRateProfile(preset)
	return []string{
		"-c:v", "h264_qsv",
		"-preset", "veryfast",
		"-global_quality", "24",
		"-look_ahead", "0",
		"-profile:v", "high",
		"-level", "4.1",
		"-pix_fmt", "nv12",
		"-g", "48",
		"-vf", composeVF(rp.scaleFilter, "format=nv12"),
		"-maxrate", rp.maxRate,
		"-bufsize", rp.bufSize,
	}
}

// VideoToolboxEncoder encodes 8-bit H.264 via Apple VideoToolbox on macOS.
type VideoToolboxEncoder struct{}

func (VideoToolboxEncoder) Name() string           { return string(hwaccel.EncoderVideoToolbox) }
func (VideoToolboxEncoder) IsHardware() bool       { return true }
func (VideoToolboxEncoder) PreInputArgs() []string { return nil }

func (VideoToolboxEncoder) BuildVideoArgs(preset QualityPreset, _ ProbeResult) []string {
	rp := qualityRateProfile(preset)
	return []string{
		"-c:v", "h264_videotoolbox",
		"-profile:v", "high",
		"-level", "4.1",
		"-pix_fmt", "yuv420p",
		"-g", "48",
		"-vf", composeVF(rp.scaleFilter, "format=yuv420p"),
		"-b:v", rp.targetBitrate,
		"-maxrate", rp.maxRate,
		"-bufsize", rp.bufSize,
	}
}

// VAAPIEncoder encodes 8-bit H.264 via Linux VAAPI using CPU decode/scale + nv12 hwupload.
type VAAPIEncoder struct {
	Device string
}

func (VAAPIEncoder) Name() string     { return string(hwaccel.EncoderVAAPI) }
func (VAAPIEncoder) IsHardware() bool { return true }

func (e VAAPIEncoder) PreInputArgs() []string {
	dev := strings.TrimSpace(e.Device)
	if dev == "" {
		dev = hwaccel.DefaultVAAPIDevice
	}
	return []string{"-vaapi_device", dev}
}

func (VAAPIEncoder) BuildVideoArgs(preset QualityPreset, _ ProbeResult) []string {
	rp := qualityRateProfile(preset)
	return []string{
		"-c:v", "h264_vaapi",
		"-profile:v", "high",
		"-level", "41",
		"-g", "48",
		"-vf", composeVF(rp.scaleFilter, "format=nv12,hwupload"),
		"-b:v", rp.targetBitrate,
		"-maxrate", rp.maxRate,
		"-bufsize", rp.bufSize,
	}
}
