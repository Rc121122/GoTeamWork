// Types mirroring the Go structs the app sends (see internal/model and
// internal/app). Field names follow the Go JSON tags.

export interface User {
  id: string;
  name: string;
  roomId?: string;
  isOnline: boolean;
}

export interface Room {
  id: string;
  name: string;
  ownerId: string;
  userIds: string[];
  approvedUserIds: string[];
}

export interface Invite {
  id: string;
  inviterId: string;
  inviter: string;
  inviteeId: string;
  message: string;
  roomId?: string;
  roomName?: string;
  expiresAt: number; // unix seconds
}

// --- timeline ---------------------------------------------------------------

export interface FileEntry {
  name: string;
  size: number;
  dir?: boolean;
}

export type FileStatus = "pending" | "ready" | "failed";

interface EntryBase {
  id: string;
  roomId: string;
  userId: string;
  userName: string;
  time: number; // unix seconds
  hash: string;
  parentHash?: string;
}

export type ChatEntry = EntryBase & { kind: "chat"; body: { text: string } };
export type TextEntry = EntryBase & { kind: "text"; body: { text: string } };
export type ImageEntry = EntryBase & {
  kind: "image";
  body: { png: string; width: number; height: number }; // png is base64
};
export type FilesEntry = EntryBase & {
  kind: "files";
  body: {
    entries: FileEntry[];
    totalSize: number;
    status: FileStatus;
    error?: string;
    encoding?: string;
    storedSize?: number;
  };
};

export type Entry = ChatEntry | TextEntry | ImageEntry | FilesEntry;
export type SharedEntry = TextEntry | ImageEntry | FilesEntry;

export function isShared(e: Entry): e is SharedEntry {
  return e.kind !== "chat";
}

// --- app ---------------------------------------------------------------------

export interface SessionInfo {
  user: User;
  serverName: string;
  address: string;
  fingerprint: string;
  isHost: boolean;
  /** Connected through the internet tunnel. */
  internet: boolean;
}

export interface FoundHost {
  name: string;
  address: string;
  addresses: string[];
  fingerprint?: string;
  source: "mdns" | "scan";
  trusted: boolean;
}

export interface HostInfo {
  name: string;
  port: number;
  addresses: string[];
  joinCode: string;
  fingerprint: string;
  discoverable: boolean;
  /** Also accepting guests over the internet. */
  internet: boolean;
  /** Tunnel address plus join code; a secret, like the code. */
  internetInvite?: string;
  /** False in LAN-only builds. */
  internetAvailable: boolean;
}

export interface HostOverview {
  info: HostInfo;
  users: User[];
  rooms: Room[];
}

export interface ConnectRequest {
  address: string;
  joinCode: string;
  fingerprint: string;
  name: string;
}

// --- events ------------------------------------------------------------------

export type HostEventType =
  | "connected"
  | "user_created"
  | "user_online"
  | "user_offline"
  | "room_created"
  | "room_updated"
  | "room_deleted"
  | "user_invited"
  | "invite_declined"
  | "user_joined"
  | "user_left"
  | "join_request"
  | "entry_added"
  | "entry_updated";

export interface HostEvent<T = unknown> {
  type: HostEventType;
  data: T;
  timestamp: number;
}

export interface MembershipPayload {
  roomId: string;
  roomName: string;
  userId: string;
  userName: string;
  ownerId?: string;
}

export interface JoinRequestPayload {
  roomId: string;
  roomName: string;
  requesterId: string;
  requesterName: string;
}

export interface RoomRef {
  roomId: string;
  roomName: string;
}

export interface ConnectionState {
  state: "online" | "reconnecting" | "offline";
  message?: string;
}

export interface TransferState {
  entryId: string;
  direction: "upload" | "download";
  state: "running" | "done" | "failed" | "cancelled";
  done: number;
  total: number;
  paths?: string[];
  error?: string;
}

export interface ClipboardHint {
  kind: "text" | "image" | "file";
  preview: string;
  screenX: number;
  screenY: number;
  hasXY: boolean;
}

export interface Notice {
  level: "info" | "error";
  message: string;
}
