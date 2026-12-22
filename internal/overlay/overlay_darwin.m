//go:build darwin

// Native overlay for macOS; see overlay.go. Compiled with ARC.
#import <Cocoa/Cocoa.h>
#import <CoreGraphics/CoreGraphics.h>
#import <objc/runtime.h>

static void onMain(dispatch_block_t block) {
	if ([NSThread isMainThread]) { block(); return; }
	dispatch_sync(dispatch_get_main_queue(), block);
}

static NSWindow *mainWindow(void) {
	for (NSWindow *w in [NSApp windows]) {
		if ([NSStringFromClass([w class]) isEqualToString:@"WailsWindow"]) return w;
	}
	return nil;
}

// What Enter changed, so Exit can put it back.
static BOOL active = NO;
static NSRect savedFrame;
static NSWindowLevel savedLevel;
static NSWindowCollectionBehavior savedBehavior;
static BOOL savedVisible, savedMini, savedShadow, savedOpaque;
static NSColor *savedBackground;
static CGWindowID savedAbove = 0; // the window just above ours, if any
static BOOL tookFocus = NO;
static NSRunningApplication *previousApp;

// windowAbove returns the number of the closest normal window above w on
// screen, so Exit can slide w back underneath it.
static CGWindowID windowAbove(NSWindow *w) {
	if (!w.isVisible) return 0;
	NSArray *list = CFBridgingRelease(CGWindowListCopyWindowInfo(
		kCGWindowListOptionOnScreenAboveWindow | kCGWindowListExcludeDesktopElements, (CGWindowID)w.windowNumber));
	for (NSDictionary *info in [list reverseObjectEnumerator]) {
		if ([info[(id)kCGWindowLayer] intValue] == 0) return [info[(id)kCGWindowNumber] unsignedIntValue];
	}
	return 0;
}

static void setButtonsHidden(NSWindow *w, BOOL hidden) {
	for (NSNumber *b in @[ @(NSWindowCloseButton), @(NSWindowMiniaturizeButton), @(NSWindowZoomButton) ]) {
		[[w standardWindowButton:(NSWindowButton)b.integerValue] setHidden:hidden];
	}
}

int gtwOverlayEnter(int width, int height, int focus) {
	__block int ok = 0;
	onMain(^{
		NSWindow *w = mainWindow();
		if (w == nil) return;
		if (!active) {
			savedFrame = w.frame;
			savedLevel = w.level;
			savedBehavior = w.collectionBehavior;
			savedVisible = w.isVisible;
			savedMini = w.isMiniaturized;
			savedShadow = w.hasShadow;
			savedOpaque = w.isOpaque;
			savedBackground = w.backgroundColor;
			savedAbove = windowAbove(w);
			tookFocus = NO;
			// Remember who had focus, to give it back if the overlay ends up
			// with it (when asked to, or after a click on Undo).
			NSRunningApplication *front = NSWorkspace.sharedWorkspace.frontmostApplication;
			previousApp = [front isEqual:NSRunningApplication.currentApplication] ? nil : front;
			active = YES;
		}

		// Above the pointer, or below it when there is no room.
		NSPoint p = [NSEvent mouseLocation];
		NSScreen *screen = NSScreen.mainScreen;
		for (NSScreen *s in NSScreen.screens) {
			if (NSMouseInRect(p, s.frame, NO)) { screen = s; break; }
		}
		NSRect vis = screen.visibleFrame;
		CGFloat x = p.x - width / 2.0, y = p.y + 14;
		if (y + height > NSMaxY(vis)) y = p.y - height - 14;
		x = MAX(NSMinX(vis) + 4, MIN(x, NSMaxX(vis) - width - 4));
		y = MAX(NSMinY(vis) + 4, MIN(y, NSMaxY(vis) - height - 4));

		setButtonsHidden(w, YES);
		w.level = NSStatusWindowLevel;
		w.collectionBehavior = NSWindowCollectionBehaviorCanJoinAllSpaces | NSWindowCollectionBehaviorFullScreenAuxiliary |
			NSWindowCollectionBehaviorTransient | NSWindowCollectionBehaviorIgnoresCycle;
		w.hasShadow = NO;
		w.opaque = NO;
		w.backgroundColor = NSColor.clearColor;
		if (w.isMiniaturized) [w deminiaturize:nil];
		[w setFrame:NSMakeRect(x, y, width, height) display:YES animate:NO];

		if (focus) {
			tookFocus = YES;
			[NSApp activateIgnoringOtherApps:YES];
			[w makeKeyAndOrderFront:nil];
		} else {
			[w orderFrontRegardless]; // shown, but the other app keeps focus
		}
		ok = 1;
	});
	return ok;
}

void gtwOverlayExit(void) {
	onMain(^{
		NSWindow *w = mainWindow();
		if (w == nil || !active) return;
		active = NO;
		if (!savedVisible) [w orderOut:nil];
		w.level = savedLevel;
		w.collectionBehavior = savedBehavior;
		w.hasShadow = savedShadow;
		w.opaque = savedOpaque;
		w.backgroundColor = savedBackground;
		setButtonsHidden(w, NO);
		BOOL giveBack = previousApp != nil && (tookFocus || NSApp.isActive);
		if (savedVisible && savedAbove != 0 && !giveBack) {
			[w orderWindow:NSWindowBelow relativeTo:(NSInteger)savedAbove];
		}
		[w setFrame:savedFrame display:savedVisible animate:NO];
		if (savedVisible && savedMini) [w miniaturize:nil];
		if (giveBack) [previousApp activateWithOptions:0];
		previousApp = nil;
		savedBackground = nil;
	});
}

// With the window closed the app keeps running in the background. Wails'
// app delegate does not handle a click on the Dock icon, so add the
// standard handler: show the window again.
static BOOL gtwReopen(id self, SEL _cmd, NSApplication *app, BOOL hasVisibleWindows) {
	if (!active) {
		NSWindow *w = mainWindow();
		if (w != nil && !w.isVisible) [w makeKeyAndOrderFront:nil];
	}
	return YES;
}

void gtwInstallReopen(void) {
	dispatch_async(dispatch_get_main_queue(), ^{
		id delegate = [NSApp delegate];
		if (delegate == nil) return;
		SEL sel = @selector(applicationShouldHandleReopen:hasVisibleWindows:);
		Class cls = [delegate class];
		if ([cls instancesRespondToSelector:sel]) return;
		NSString *types = [NSString stringWithFormat:@"%s%s%s%s%s", @encode(BOOL), @encode(id), @encode(SEL), @encode(id), @encode(BOOL)];
		class_addMethod(cls, sel, (IMP)gtwReopen, types.UTF8String);
	});
}
