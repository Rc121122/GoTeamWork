// This file mirrors what `wails generate module` writes for the Go types the
// app exposes. `wails dev` and `wails build` regenerate it; the frontend only
// relies on the field names, which match the Go JSON tags.

export namespace model {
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
		expiresAt: number;
	}
	export interface Entry {
		id: string;
		roomId: string;
		userId: string;
		userName: string;
		time: number;
		parentHash?: string;
		hash: string;
		kind: string;
		body: any;
	}
}

export namespace app {
	export interface ConnectRequest {
		address: string;
		joinCode: string;
		fingerprint: string;
		name: string;
	}
	export interface SessionInfo {
		user: model.User;
		serverName: string;
		address: string;
		fingerprint: string;
		isHost: boolean;
	}
	export interface FoundHost {
		name: string;
		address: string;
		addresses: string[];
		fingerprint?: string;
		source: string;
		trusted: boolean;
	}
	export interface HostInfo {
		name: string;
		port: number;
		addresses: string[];
		joinCode: string;
		fingerprint: string;
		discoverable: boolean;
		internet: boolean;
		internetInvite?: string;
		internetAvailable: boolean;
	}
	export interface HostOverview {
		info: HostInfo;
		users: model.User[];
		rooms: model.Room[];
	}
	export interface RecentItem {
		entryId: string;
		kind: string;
		preview: string;
		userName: string;
		mine: boolean;
		time: number;
		size?: number;
		image?: string;
	}
	export interface PasteResult {
		kind: string;
		note?: string;
	}
	export interface ShortcutInfo {
		label: string;
		available: boolean;
		problem?: string;
	}
}
