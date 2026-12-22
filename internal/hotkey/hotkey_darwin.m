//go:build darwin

// Carbon hotkey registration; see hotkey_darwin.go.
#import <Carbon/Carbon.h>
#import <Cocoa/Cocoa.h>

extern void gtwHotkeyPressed(int id);

static EventHandlerRef gtwHandler = NULL;

static OSStatus gtwOnHotkey(EventHandlerCallRef next, EventRef event, void *data) {
	EventHotKeyID hk;
	if (GetEventParameter(event, kEventParamDirectObject, typeEventHotKeyID, NULL, sizeof(hk), NULL, &hk) == noErr) {
		gtwHotkeyPressed((int)hk.id);
	}
	return noErr;
}

static void onMain(dispatch_block_t block) {
	if ([NSThread isMainThread]) { block(); return; }
	dispatch_sync(dispatch_get_main_queue(), block);
}

// gtwRegister claims Control+Shift+keyCode. It returns the hotkey ref, or
// NULL with *status set when the system refuses (usually: already taken).
void *gtwRegister(int id, int keyCode, int *status) {
	__block EventHotKeyRef ref = NULL;
	__block OSStatus st = noErr;
	onMain(^{
		if (gtwHandler == NULL) {
			EventTypeSpec spec = { kEventClassKeyboard, kEventHotKeyPressed };
			InstallApplicationEventHandler(&gtwOnHotkey, 1, &spec, NULL, &gtwHandler);
		}
		EventHotKeyID hk = { 'GTWk', (UInt32)id };
		st = RegisterEventHotKey((UInt32)keyCode, controlKey | shiftKey, hk, GetApplicationEventTarget(), 0, &ref);
	});
	*status = (int)st;
	return st == noErr ? (void *)ref : NULL;
}

void gtwUnregister(void *ref) {
	onMain(^{ UnregisterEventHotKey((EventHotKeyRef)ref); });
}
