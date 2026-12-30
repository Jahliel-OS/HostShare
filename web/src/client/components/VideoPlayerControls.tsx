import type { PlaybackMode, QualityPreset, SubtitleTrack } from '../../shared/types';

interface VideoPlayerControlsProps {
  useHls: boolean;
  mode: PlaybackMode;
  quality: QualityPreset;
  qualities: QualityPreset[];
  subtitles: SubtitleTrack[];
  selectedSubtitle: number | 'off';
  hostOnline: boolean;
  tapToResume: boolean;
  savedSeconds: number;
  onQualityChange: (next: QualityPreset) => void;
  onSubtitleChange: (next: number | 'off') => void;
  onTapResume: () => void;
}

export function VideoPlayerControls({
  useHls,
  mode,
  quality,
  qualities,
  subtitles,
  selectedSubtitle,
  hostOnline,
  tapToResume,
  savedSeconds,
  onQualityChange,
  onSubtitleChange,
  onTapResume,
}: VideoPlayerControlsProps) {
  const badgeText = useHls
    ? mode === 'remux' && quality === 'original'
      ? 'HLS REMUX'
      : 'HLS TRANSCODE'
    : 'DIRECT PLAY';

  return (
    <>
      <div className="hs-media-controls-bar">
        <div className="hs-media-controls-group">
          <span className="eu-badge">{badgeText}</span>
        </div>
        <div className="hs-media-controls-group">
          {qualities.length > 1 && (
            <label>
              <span>Quality </span>
              <select
                aria-label="Video quality"
                className="hs-media-select"
                value={quality}
                onChange={(ev) => onQualityChange(ev.target.value as QualityPreset)}
              >
                {qualities.map((q) => (
                  <option key={q} value={q}>
                    {q === 'original' ? 'Auto / Original' : q}
                  </option>
                ))}
              </select>
            </label>
          )}
          {subtitles.length > 0 && (
            <label>
              <span>Subtitles </span>
              <select
                aria-label="Subtitle track"
                className="hs-media-select"
                value={selectedSubtitle === 'off' ? 'off' : String(selectedSubtitle)}
                onChange={(ev) => {
                  const val = ev.target.value;
                  onSubtitleChange(val === 'off' ? 'off' : Number.parseInt(val, 10));
                }}
              >
                <option value="off">Off</option>
                {subtitles.map((sub, idx) => (
                  <option key={sub.index} value={String(idx)}>
                    {sub.title || sub.language || `Track ${sub.index + 1}`}
                  </option>
                ))}
              </select>
            </label>
          )}
        </div>
      </div>

      {!hostOnline && (
        <div className="hs-media-status-bar hs-media-status-alert" role="status">
          <strong>HOST OFFLINE</strong>
          <span>
            Playback paused at {Math.floor(savedSeconds)}s. Will resume automatically on reconnect.
          </span>
        </div>
      )}
      {tapToResume && hostOnline && (
        <div className="hs-media-status-bar">
          <span>Host reconnected.</span>
          <button
            type="button"
            className="eu-btn hs-btn-sm"
            data-variant="primary"
            onClick={onTapResume}
          >
            Tap to Resume
          </button>
        </div>
      )}
    </>
  );
}
