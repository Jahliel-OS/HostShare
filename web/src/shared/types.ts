export type MediaType = 'video' | 'image' | 'other';

export interface FileItem {
  id: string;
  name: string;
  size_bytes: number;
  mime_type: string;
  modified_at: string;
  etag: string;
  has_thumbnail: boolean;
  media_type: MediaType;
  root_id?: number;
  root_name?: string;
  rel_dir?: string;
}

export interface HostInfo {
  domain: string;
  status: 'online' | 'shutting_down';
  file_count: number;
  ffmpeg_available: boolean;
}

export interface HostStatusEvent {
  type: 'host_status';
  status: 'online' | 'shutting_down';
  domain: string;
  timestamp: string;
}

export interface CatalogUpdatedEvent {
  type: 'catalog_updated';
  domain: string;
  timestamp: string;
}

export interface SessionRevokedEvent {
  type: 'session_revoked';
  reason: string;
  timestamp: string;
}

export type AuthMode = 'open' | 'static' | 'dynamic';

export interface AuthStatus {
  mode: AuthMode;
  domain: string;
  authenticated: boolean;
  username?: string;
  session_id?: string;
  expires_at?: string;
}

export interface LoginResponse {
  username: string;
  domain: string;
  session_id: string;
  expires_at: string;
}

export interface WatchedRecord {
  file_id: string;
  watched: boolean;
  position_seconds: number;
  updated_at: string;
}

export interface FileRequestResponse {
  id: string;
  client_name: string;
  message: string;
  status: string;
  created_at: string;
}

export interface ApiErrorEnvelope {
  error: {
    code: string;
    message: string;
  };
}

export type ConnectionStatus = 'connecting' | 'online' | 'offline';
