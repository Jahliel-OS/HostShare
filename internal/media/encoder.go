package media

// VideoEncoder builds FFmpeg video encoding arguments for Tier 3 transcodes.
// Hardware-accelerated encoders (NVENC, QSV, VideoToolbox, VAAPI) implement this interface.
type VideoEncoder interface {
	Name() string
	BuildVideoArgs(preset QualityPreset, probe ProbeResult) []string
}

// Libx264Encoder is the universal CPU H.264 encoder for Tier 3 HLS transcoding.
type Libx264Encoder struct{}

// Name returns the FFmpeg encoder identifier.
func (Libx264Encoder) Name() string {
	return "libx264"
}

// BuildVideoArgs returns browser-safe 8-bit H.264 encoding flags with data-rate caps.
func (Libx264Encoder) BuildVideoArgs(preset QualityPreset, _ ProbeResult) []string {
	args := []string{
		"-c:v", "libx264",
		"-preset", "veryfast",
		"-crf", "24",
		"-profile:v", "high",
		"-level", "4.1",
		"-pix_fmt", "yuv420p",
		"-g", "48",
		"-keyint_min", "48",
		"-sc_threshold", "0",
	}

	switch preset {
	case Quality720p:
		args = append(args,
			"-vf", "scale=-2:min(720\\,ih)",
			"-maxrate", "3000k",
			"-bufsize", "6000k",
		)
	case Quality480p:
		args = append(args,
			"-vf", "scale=-2:min(480\\,ih)",
			"-maxrate", "1500k",
			"-bufsize", "3000k",
		)
	default:
		args = append(args,
			"-maxrate", "8000k",
			"-bufsize", "16000k",
		)
	}
	return args
}
