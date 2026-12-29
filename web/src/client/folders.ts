import type { FileItem, WatchedRecord } from '../shared/types';

export interface FolderLocation {
  rootId: number | null;
  relDir: string;
}

export interface FolderEntry {
  key: string;
  name: string;
  rootId: number;
  rootName: string;
  relDir: string;
  itemCount: number;
  subfolderCount: number;
  totalBytes: number;
  latestModifiedAt: string;
  allWatched: boolean;
}

export interface BreadcrumbItem {
  label: string;
  location: FolderLocation;
}

export interface ResolvedFolderView {
  effectiveLocation: FolderLocation;
  parentLocation: FolderLocation | null;
  hasMultipleRoots: boolean;
  rootDisplayNames: Map<number, string>;
  breadcrumbs: BreadcrumbItem[];
  folders: FolderEntry[];
  files: FileItem[];
}

export const ALL_SHARES_LOCATION: FolderLocation = {
  rootId: null,
  relDir: '',
};

/**
 * Normalizes a relative directory path into slash-separated segments, stripping
 * leading/trailing slashes and ignoring empty, ".", or ".." traversal segments.
 */
export function normalizeRelDir(raw: string | undefined | null): string {
  if (!raw) {
    return '';
  }
  const parts = raw
    .replace(/\\/g, '/')
    .split('/')
    .map((seg) => seg.trim())
    .filter((seg) => seg !== '' && seg !== '.' && seg !== '..');
  return parts.join('/');
}

/**
 * Parses folder navigation state from URL query parameters (?root=1&dir=Anime/OVAs).
 */
export function parseLocationFromSearch(search: string): FolderLocation {
  const params = new URLSearchParams(search);
  const rawRoot = params.get('root');
  let rootId: number | null = null;
  if (rawRoot !== null && rawRoot.trim() !== '') {
    const parsed = Number.parseInt(rawRoot, 10);
    if (Number.isInteger(parsed) && parsed >= 0 && String(parsed) === rawRoot.trim()) {
      rootId = parsed;
    }
  }
  const relDir = normalizeRelDir(params.get('dir'));
  return { rootId, relDir };
}

/**
 * Serializes a FolderLocation into a URL query string while preserving unrelated query params.
 */
export function serializeLocationToSearch(
  location: FolderLocation,
  currentSearch = '',
): string {
  const params = new URLSearchParams(currentSearch);
  const normDir = normalizeRelDir(location.relDir);
  if (location.rootId !== null) {
    params.set('root', String(location.rootId));
  } else {
    params.delete('root');
  }
  if (normDir !== '') {
    params.set('dir', normDir);
  } else {
    params.delete('dir');
  }
  const encoded = params.toString();
  return encoded ? `?${encoded}` : '';
}

export function locationsEqual(a: FolderLocation, b: FolderLocation): boolean {
  return a.rootId === b.rootId && normalizeRelDir(a.relDir) === normalizeRelDir(b.relDir);
}

/**
 * Builds unique display labels per shared root ID without ever exposing OS paths.
 */
export function buildRootDisplayNames(files: readonly FileItem[]): Map<number, string> {
  const rawNames = new Map<number, string>();
  for (const file of files) {
    const rootId = file.root_id ?? 0;
    if (!rawNames.has(rootId)) {
      const label = (file.root_name ?? '').trim();
      rawNames.set(rootId, label || 'Shared');
    }
  }

  const labelCounts = new Map<string, number>();
  for (const name of rawNames.values()) {
    labelCounts.set(name, (labelCounts.get(name) ?? 0) + 1);
  }

  const displayNames = new Map<number, string>();
  const seenIndex = new Map<string, number>();
  for (const [rootId, name] of rawNames.entries()) {
    if ((labelCounts.get(name) ?? 0) > 1) {
      const n = (seenIndex.get(name) ?? 0) + 1;
      seenIndex.set(name, n);
      displayNames.set(rootId, `${name} (${n})`);
    } else {
      displayNames.set(rootId, name);
    }
  }
  return displayNames;
}

/**
 * Formats a file's relative folder badge for search results and modal subtitles.
 */
export function formatFileFolderPath(
  file: FileItem,
  hasMultipleRoots: boolean,
  rootDisplayNames?: ReadonlyMap<number, string>,
): string {
  const rootId = file.root_id ?? 0;
  const rootLabel = rootDisplayNames?.get(rootId) ?? ((file.root_name ?? '').trim() || 'Shared');
  const relDir = normalizeRelDir(file.rel_dir);
  const formattedRel = relDir ? relDir.split('/').join(' / ') : '';

  if (hasMultipleRoots) {
    return formattedRel ? `${rootLabel} / ${formattedRel}` : rootLabel;
  }
  return formattedRel || rootLabel;
}

/**
 * Resolves the active folder view (child folders, direct files, breadcrumbs, and parent)
 * for the given catalog and requested URL location.
 */
export function resolveFolderView(
  files: readonly FileItem[],
  requested: FolderLocation,
  watchedMap: Readonly<Record<string, WatchedRecord>> = {},
): ResolvedFolderView {
  const rootDisplayNames = buildRootDisplayNames(files);
  const rootIds = Array.from(rootDisplayNames.keys());
  const hasMultipleRoots = rootIds.length > 1;

  if (files.length === 0 || rootIds.length === 0) {
    return {
      effectiveLocation: ALL_SHARES_LOCATION,
      parentLocation: null,
      hasMultipleRoots: false,
      rootDisplayNames,
      breadcrumbs: [{ label: 'All Shares', location: ALL_SHARES_LOCATION }],
      folders: [],
      files: [],
    };
  }

  // Multi-root top level ("All Shares") shows each shared root as a navigable folder card.
  if (hasMultipleRoots && (requested.rootId === null || !rootDisplayNames.has(requested.rootId))) {
    const folders = rootIds.map((rootId) => {
      const rootName = rootDisplayNames.get(rootId) ?? 'Shared';
      const rootFiles = files.filter((f) => (f.root_id ?? 0) === rootId);
      const childSubfolders = new Set<string>();
      for (const f of rootFiles) {
        const rel = normalizeRelDir(f.rel_dir);
        if (rel !== '') {
          const firstSeg = rel.split('/')[0];
          if (firstSeg) {
            childSubfolders.add(firstSeg);
          }
        }
      }
      return buildFolderEntry({
        key: `root:${rootId}`,
        name: rootName,
        rootId,
        rootName,
        relDir: '',
        files: rootFiles,
        subfolderCount: childSubfolders.size,
        watchedMap,
      });
    });

    return {
      effectiveLocation: ALL_SHARES_LOCATION,
      parentLocation: null,
      hasMultipleRoots: true,
      rootDisplayNames,
      breadcrumbs: [{ label: 'All Shares', location: ALL_SHARES_LOCATION }],
      folders,
      files: [],
    };
  }

  // Single-root mode or inside a specific shared root.
  const activeRootId = hasMultipleRoots
    ? (requested.rootId as number)
    : (rootIds[0] as number);
  const activeRootName = rootDisplayNames.get(activeRootId) ?? 'Shared';
  const rootFiles = files.filter((f) => (f.root_id ?? 0) === activeRootId);

  let effectiveRelDir = normalizeRelDir(requested.relDir);
  if (!hasMultipleRoots && requested.rootId !== null && requested.rootId !== activeRootId) {
    effectiveRelDir = '';
  }

  // If the requested subfolder no longer exists (e.g. deleted on Host), walk up to the nearest valid ancestor.
  while (effectiveRelDir !== '' && !hasFilesUnderDir(rootFiles, effectiveRelDir)) {
    const idx = effectiveRelDir.lastIndexOf('/');
    effectiveRelDir = idx >= 0 ? effectiveRelDir.slice(0, idx) : '';
  }

  const directFiles: FileItem[] = [];
  const childBuckets = new Map<string, { files: FileItem[]; subdirs: Set<string> }>();
  const prefix = effectiveRelDir === '' ? '' : `${effectiveRelDir}/`;

  for (const file of rootFiles) {
    const rel = normalizeRelDir(file.rel_dir);
    if (rel === effectiveRelDir) {
      directFiles.push(file);
      continue;
    }
    if (prefix === '' ? rel !== '' : rel.startsWith(prefix)) {
      const remainder = prefix === '' ? rel : rel.slice(prefix.length);
      const segments = remainder.split('/');
      const nextSeg = segments[0];
      if (!nextSeg) {
        continue;
      }
      let bucket = childBuckets.get(nextSeg);
      if (!bucket) {
        bucket = { files: [], subdirs: new Set<string>() };
        childBuckets.set(nextSeg, bucket);
      }
      bucket.files.push(file);
      if (segments.length > 1 && segments[1]) {
        bucket.subdirs.add(segments[1]);
      }
    }
  }

  const folders: FolderEntry[] = [];
  for (const [childName, bucket] of childBuckets.entries()) {
    const childRelDir = effectiveRelDir === '' ? childName : `${effectiveRelDir}/${childName}`;
    folders.push(
      buildFolderEntry({
        key: `dir:${activeRootId}:${childRelDir}`,
        name: childName,
        rootId: activeRootId,
        rootName: activeRootName,
        relDir: childRelDir,
        files: bucket.files,
        subfolderCount: bucket.subdirs.size,
        watchedMap,
      }),
    );
  }

  const breadcrumbs: BreadcrumbItem[] = [
    { label: 'All Shares', location: ALL_SHARES_LOCATION },
  ];
  if (hasMultipleRoots) {
    breadcrumbs.push({
      label: activeRootName,
      location: { rootId: activeRootId, relDir: '' },
    });
  }
  if (effectiveRelDir !== '') {
    const segments = effectiveRelDir.split('/');
    let running = '';
    for (const seg of segments) {
      running = running === '' ? seg : `${running}/${seg}`;
      breadcrumbs.push({
        label: seg,
        location: { rootId: activeRootId, relDir: running },
      });
    }
  }

  const effectiveLocation: FolderLocation =
    !hasMultipleRoots && effectiveRelDir === ''
      ? ALL_SHARES_LOCATION
      : { rootId: activeRootId, relDir: effectiveRelDir };

  let parentLocation: FolderLocation | null = null;
  if (effectiveRelDir !== '') {
    const idx = effectiveRelDir.lastIndexOf('/');
    const parentRel = idx >= 0 ? effectiveRelDir.slice(0, idx) : '';
    parentLocation =
      !hasMultipleRoots && parentRel === ''
        ? ALL_SHARES_LOCATION
        : { rootId: activeRootId, relDir: parentRel };
  } else if (hasMultipleRoots) {
    parentLocation = ALL_SHARES_LOCATION;
  }

  return {
    effectiveLocation,
    parentLocation,
    hasMultipleRoots,
    rootDisplayNames,
    breadcrumbs,
    folders,
    files: directFiles,
  };
}

function hasFilesUnderDir(rootFiles: readonly FileItem[], dir: string): boolean {
  const prefix = `${dir}/`;
  for (const file of rootFiles) {
    const rel = normalizeRelDir(file.rel_dir);
    if (rel === dir || rel.startsWith(prefix)) {
      return true;
    }
  }
  return false;
}

function buildFolderEntry(params: {
  key: string;
  name: string;
  rootId: number;
  rootName: string;
  relDir: string;
  files: readonly FileItem[];
  subfolderCount: number;
  watchedMap: Readonly<Record<string, WatchedRecord>>;
}): FolderEntry {
  let totalBytes = 0;
  let latestTs = 0;
  let latestModifiedAt = '';
  let watchedCount = 0;

  for (const f of params.files) {
    totalBytes += f.size_bytes;
    const ts = Date.parse(f.modified_at);
    if (!Number.isNaN(ts) && ts >= latestTs) {
      latestTs = ts;
      latestModifiedAt = f.modified_at;
    }
    if (params.watchedMap[f.id]?.watched) {
      watchedCount += 1;
    }
  }

  return {
    key: params.key,
    name: params.name,
    rootId: params.rootId,
    rootName: params.rootName,
    relDir: params.relDir,
    itemCount: params.files.length,
    subfolderCount: params.subfolderCount,
    totalBytes,
    latestModifiedAt,
    allWatched: params.files.length > 0 && watchedCount === params.files.length,
  };
}
