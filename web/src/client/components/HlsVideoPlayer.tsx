import Hls from 'hls.js';
import { useEffect, useRef, useState, type MutableRefObject } from 'react';
import { fetchMediaInfo, fileContentUrl, fileHlsUrl, fileSubtitleUrl } from '../../shared/api';
import type {
  ConnectionStatus,
  FileItem,
  MediaInfo,
  QualityPreset,
  WatchedRecord,
} from '../../shared/types';
import { extractFileExtension, isBrowserPlayableVideo } from '../media';
import { VideoPlayerControls } from './VideoPlayerControls';

interface HlsVideoPlayerProps {
  file: FileItem;
  watched?: WatchedRecord;
  connection: ConnectionStatus;
  savedTimeRef: MutableRefObject<number>;
  onSaveProgress: (file: FileItem, watched: boolean, positionSeconds: number) => void;
}

export function HlsVideoPlayer({
  file,
  watched,
  connection,
  savedTimeRef,
  onSaveProgress,
}: HlsVideoPlayerProps) {
  const videoRef = useRef<HTMLVideoElement | null>(null);
  const pausedByDisconnectRef = useRef(false);
  const lastSavedStampRef = useRef<number>(0);

  const [mediaInfo, setMediaInfo] = useState<MediaInfo | null>(null);
  const [infoLoaded, setInfoLoaded] = useState(false);
  const [quality, setQuality] = useState<QualityPreset>('original');
  const [selectedSubtitle, setSelectedSubtitle] = useState<number | 'off'>('off');
  const [streamRev, setStreamRev] = useState(0);
  const [tapToResume, setTapToResume] = useState(false);
  const [playbackFailed, setPlaybackFailed] = useState(false);

  const isWatched = Boolean(watched?.watched);
  const hostOnline = connection === 'online';
  const extLabel = extractFileExtension(file.name).toUpperCase();

  useEffect(() => {
    setMediaInfo(null);
    setInfoLoaded(false);
    setQuality('original');
    setSelectedSubtitle('off');
    setStreamRev(0);
    setTapToResume(false);
    setPlaybackFailed(false);

    const ctrl = new AbortController();
    fetchMediaInfo(file.id, ctrl.signal)
      .then((info) => {
        setMediaInfo(info);
        setInfoLoaded(true);
      })
      .catch((err: unknown) => {
        if (err instanceof DOMException && err.name === 'AbortError') {
          return;
        }
        setMediaInfo({
          mode: isBrowserPlayableVideo(file) ? 'direct' : 'download',
          duration_seconds: 0,
          qualities: isBrowserPlayableVideo(file) ? ['original'] : [],
          subtitles: [],
          ffmpeg_available: false,
        });
        setInfoLoaded(true);
      });

    return () => ctrl.abort();
  }, [file]);

  const mode = mediaInfo?.mode ?? (isBrowserPlayableVideo(file) ? 'direct' : 'download');
  const useHls =
    infoLoaded &&
    mode !== 'download' &&
    (mode === 'remux' || mode === 'transcode' || quality !== 'original');

  // Mount HLS.js (preferred) or native HLS / Direct Play source.
  useEffect(() => {
    if (!infoLoaded || mode === 'download' || playbackFailed) {
      return;
    }
    const video = videoRef.current;
    if (!video) {
      return;
    }

    if (!useHls) {
      const directSrc =
        streamRev > 0
          ? `${fileContentUrl(file.id, 'stream')}&rev=${streamRev}`
          : fileContentUrl(file.id, 'stream');
      if (video.getAttribute('src') !== directSrc) {
        video.src = directSrc;
      }
      return;
    }

    const hlsSrc = fileHlsUrl(file.id, quality);
    if (Hls.isSupported()) {
      const hls = new Hls({
        maxBufferLength: 30,
        backBufferLength: 15,
        enableWorker: true,
      });
      let mediaRecovered = false;
      hls.on(Hls.Events.ERROR, (_ev, data) => {
        if (!data.fatal) {
          return;
        }
        if (data.type === Hls.ErrorTypes.NETWORK_ERROR && hostOnline) {
          hls.startLoad();
          return;
        }
        if (data.type === Hls.ErrorTypes.MEDIA_ERROR && !mediaRecovered) {
          mediaRecovered = true;
          hls.recoverMediaError();
          return;
        }
        hls.destroy();
        if (hostOnline) {
          setPlaybackFailed(true);
        }
      });
      hls.loadSource(hlsSrc);
      hls.attachMedia(video);
      return () => {
        hls.destroy();
      };
    }

    if (video.canPlayType('application/vnd.apple.mpegurl') !== '') {
      video.src = hlsSrc;
      return;
    }

    setPlaybackFailed(true);
  }, [infoLoaded, mode, useHls, file.id, quality, streamRev, playbackFailed, hostOnline]);

  // Sync selected subtitle track with <video>.textTracks.
  useEffect(() => {
    const video = videoRef.current;
    if (!video || !video.textTracks) {
      return;
    }
    const tracks = video.textTracks;
    for (let i = 0; i < tracks.length; i += 1) {
      const track = tracks[i];
      if (!track) {
        continue;
      }
      track.mode = selectedSubtitle !== 'off' && i === selectedSubtitle ? 'showing' : 'disabled';
    }
  }, [selectedSubtitle, mediaInfo]);

  // Auto-pause on Host disconnect; resume on reconnect.
  useEffect(() => {
    if (!infoLoaded || mode === 'download' || playbackFailed) {
      return;
    }
    const video = videoRef.current;
    if (!video) {
      return;
    }

    if (!hostOnline) {
      if (!video.paused) {
        pausedByDisconnectRef.current = true;
      }
      if (Number.isFinite(video.currentTime) && video.currentTime > 0) {
        savedTimeRef.current = video.currentTime;
        onSaveProgress(file, isWatched, video.currentTime);
      }
      video.pause();
      setTapToResume(false);
      return;
    }

    if (pausedByDisconnectRef.current) {
      pausedByDisconnectRef.current = false;
      setStreamRev((prev) => prev + 1);
    }
  }, [hostOnline, file, isWatched, infoLoaded, mode, playbackFailed, onSaveProgress, savedTimeRef]);

  if (!infoLoaded) {
    return (
      <div className="hs-file-preview-card">
        <p className="hs-file-preview-label">Inspecting media stream...</p>
      </div>
    );
  }

  if (mode === 'download' || playbackFailed) {
    return (
      <div className="hs-file-preview-card">
        <span className="hs-fallback-ext hs-preview-ext">{extLabel || 'VIDEO'}</span>
        <p className="hs-file-preview-label">
          In-browser video playback is not supported for {extLabel || 'this video container'}.
        </p>
        <p className="hs-file-preview-meta">
          Download <strong>{file.name}</strong> directly to play it in VLC, MPV, or your
          device&apos;s native media player.
        </p>
      </div>
    );
  }

  const qualities = mediaInfo?.qualities ?? ['original'];
  const subtitles = mediaInfo?.subtitles ?? [];

  return (
    <div className="hs-video-wrap">
      <video
        ref={videoRef}
        className="hs-video-player"
        controls
        playsInline
        preload="metadata"
        onLoadedMetadata={() => {
          const video = videoRef.current;
          if (!video) {
            return;
          }
          if (savedTimeRef.current > 0 && savedTimeRef.current < (video.duration || Infinity)) {
            try {
              video.currentTime = savedTimeRef.current;
            } catch {
              // Ignore seek errors on short/unseekable clips.
            }
          }
          if (streamRev > 0 && hostOnline) {
            void video.play().catch(() => setTapToResume(true));
          }
        }}
        onTimeUpdate={() => {
          const video = videoRef.current;
          if (!video || !Number.isFinite(video.currentTime)) {
            return;
          }
          savedTimeRef.current = video.currentTime;
          const now = Date.now();
          const nearEnd =
            Number.isFinite(video.duration) &&
            video.duration > 0 &&
            video.currentTime / video.duration >= 0.9;
          if (nearEnd && !isWatched) {
            lastSavedStampRef.current = now;
            onSaveProgress(file, true, video.currentTime);
            return;
          }
          if (now - lastSavedStampRef.current >= 5000) {
            lastSavedStampRef.current = now;
            onSaveProgress(file, isWatched, video.currentTime);
          }
        }}
        onEnded={() => onSaveProgress(file, true, 0)}
        onError={() => {
          if (!useHls && hostOnline) {
            setPlaybackFailed(true);
          }
        }}
      >
        {subtitles.map((sub, idx) => (
          <track
            key={sub.index}
            kind="subtitles"
            src={fileSubtitleUrl(file.id, sub.index)}
            srcLang={sub.language || 'und'}
            label={sub.title || sub.language || `Track ${sub.index + 1}`}
            default={selectedSubtitle === idx}
          />
        ))}
      </video>

      <VideoPlayerControls
        useHls={useHls}
        mode={mode}
        quality={quality}
        qualities={qualities}
        subtitles={subtitles}
        selectedSubtitle={selectedSubtitle}
        hostOnline={hostOnline}
        tapToResume={tapToResume}
        savedSeconds={savedTimeRef.current}
        onQualityChange={(next) => {
          const video = videoRef.current;
          if (video && Number.isFinite(video.currentTime) && video.currentTime > 0) {
            savedTimeRef.current = video.currentTime;
          }
          setQuality(next);
        }}
        onSubtitleChange={setSelectedSubtitle}
        onTapResume={() => {
          const video = videoRef.current;
          if (!video) {
            return;
          }
          setTapToResume(false);
          void video.play().catch(() => setTapToResume(true));
        }}
      />
    </div>
  );
}
