// The only way the frontend reaches the outside world: calls into the Go app.
// The Go side does all networking, security, discovery and file handling;
// these wrappers just give the generated bindings our own types.

import * as Go from "../../wailsjs/go/app/App";
import type {
  ConnectRequest,
  CopyMode,
  Entry,
  FoundHost,
  HostInfo,
  HostOverview,
  Invite,
  PasteResult,
  RecentItem,
  Room,
  ShortcutInfo,
  SessionInfo,
  User,
} from "./types";

const as = <T,>(p: Promise<unknown>) => p as Promise<T>;

export const backend = {
  version: () => Go.Version(),

  // hosting
  startHost: (name: string) => as<HostInfo>(Go.StartHost(name)),
  stopHost: () => Go.StopHost(),
  hostOverview: () => as<HostOverview>(Go.HostOverview()),
  newJoinCode: () => as<HostInfo>(Go.NewJoinCode()),
  setInternetSharing: (on: boolean) => as<HostInfo>(Go.SetInternetSharing(on)),
  newInternetInvite: () => as<HostInfo>(Go.NewInternetInvite()),
  joinOwnHost: (name: string) => as<SessionInfo>(Go.JoinOwnHost(name)),

  // joining
  discoverHosts: () => as<FoundHost[]>(Go.DiscoverHosts()),
  connect: (req: ConnectRequest) => as<SessionInfo>(Go.Connect(req)),
  session: () => as<SessionInfo>(Go.Session()),
  disconnect: () => Go.Disconnect(),
  forgetHosts: () => Go.ForgetHosts(),

  // people and rooms
  me: () => as<User>(Go.Me()),
  users: () => as<User[]>(Go.Users()),
  rooms: () => as<Room[]>(Go.Rooms()),
  createRoom: (name: string) => as<Room>(Go.CreateRoom(name)),
  joinRoom: (roomId: string) => as<Room>(Go.JoinRoom(roomId)),
  requestJoin: (roomId: string) => as<void>(Go.RequestJoin(roomId)),
  approveJoin: (roomId: string, userId: string) => as<Room>(Go.ApproveJoin(roomId, userId)),
  rejectJoin: (roomId: string, userId: string) => as<void>(Go.RejectJoin(roomId, userId)),
  leaveRoom: () => as<void>(Go.LeaveRoom()),
  invite: (userId: string, message = "") => as<Invite>(Go.Invite(userId, message)),
  acceptInvite: (inviteId: string) => as<Room>(Go.AcceptInvite(inviteId)),
  declineInvite: (inviteId: string) => as<void>(Go.DeclineInvite(inviteId)),

  // timeline
  timeline: (roomId: string, afterHash = "") => as<Entry[]>(Go.Timeline(roomId, afterHash)),
  sendChat: (roomId: string, text: string) => as<Entry>(Go.SendChat(roomId, text)),
  shareText: (text: string) => as<Entry>(Go.ShareText(text)),
  shareClipboard: () => as<Entry>(Go.ShareClipboard()),
  shareFiles: (paths: string[]) => as<Entry>(Go.ShareFiles(paths)),
  pickAndShareFiles: () => as<Entry | null>(Go.PickAndShareFiles()),
  copyEntry: (roomId: string, entryId: string) => as<void>(Go.CopyEntry(roomId, entryId)),
  retractEntry: (entryId: string) => as<void>(Go.RetractEntry(entryId)),

  // the clipboard gopher
  recentItems: () => as<RecentItem[]>(Go.RecentItems()),
  pasteItem: (entryId: string) => as<PasteResult>(Go.PasteItem(entryId)),
  closeOverlay: () => Go.CloseOverlay(),
  openMainWindow: () => Go.OpenMainWindow(),
  showPicker: () => Go.ShowPicker(),
  shortcutInfo: () => as<ShortcutInfo>(Go.ShortcutInfo()),
  setWindowFocused: (focused: boolean) => Go.SetWindowFocused(focused),

  // files
  download: (entryId: string) => as<string[]>(Go.Download(entryId)),
  cancelTransfer: (entryId: string) => as<boolean>(Go.CancelTransfer(entryId)),
  revealPath: (path: string) => as<void>(Go.RevealPath(path)),
  downloadsFolder: () => Go.DownloadsFolder(),

  // settings
  setCopyMode: (mode: CopyMode) => Go.SetCopyMode(mode),
};

/** Turns a rejected call into a message for a toast. */
export function errorText(err: unknown): string {
  if (typeof err === "string") return err;
  if (err instanceof Error) return err.message;
  return "Something went wrong";
}
