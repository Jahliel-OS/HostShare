import type { FileItem } from '../shared/types';

const NON_BROWSER_VIDEO_EXTENSIONS = new Set([
  '.mkv',
  '.avi',
  '.wmv',
  '.flv',
  '.ts',
  '.m2ts',
  '.vob',
  '.mpg',
  '.mpeg',
]);

const NON_BROWSER_VIDEO_MIMES = new Set([
  'video/x-matroska',
  'video/x-msvideo',
  'video/x-ms-wmv',
  'video/x-flv',
  'video/mp2t',
  'video/mpeg',
]);

const BROWSER_PLAYABLE_VIDEO_MIMES = new Set([
  'video/mp4',
  'video/webm',
  'video/ogg',
  'video/quicktime',
]);

const BROWSER_PLAYABLE_VIDEO_EXTENSIONS = new Set(['.mp4', '.m4v', '.webm', '.ogv', '.mov']);

export function extractFileExtension(name: string): string {
  const dot = name.lastIndexOf('.');
  if (dot <= 0 || dot >= name.length - 1) {
    return '';
  }
  return name.slice(dot).toLowerCase();
}

/**
 * Reports whether a video file uses a browser-streamable container (MP4/WebM/OGG/MOV).
 * Containers like MKV/AVI are rejected up front so MediaModal does not mount an unplayable
 * <video> element that fires wasted Range probes against the Host.
 */
export function isBrowserPlayableVideo(
  file: Pick<FileItem, 'name' | 'mime_type' | 'media_type'>,
): boolean {
  if (file.media_type !== 'video') {
    return false;
  }
  const ext = extractFileExtension(file.name);
  const mime = file.mime_type.trim().toLowerCase();

  if (NON_BROWSER_VIDEO_EXTENSIONS.has(ext) || NON_BROWSER_VIDEO_MIMES.has(mime)) {
    return false;
  }
  return BROWSER_PLAYABLE_VIDEO_MIMES.has(mime) || BROWSER_PLAYABLE_VIDEO_EXTENSIONS.has(ext);
}

export function isPdfFile(file: Pick<FileItem, 'name' | 'mime_type'>): boolean {
  const ext = extractFileExtension(file.name);
  const mime = file.mime_type.trim().toLowerCase();
  return ext === '.pdf' || mime === 'application/pdf';
}
