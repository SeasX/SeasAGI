#import <Cocoa/Cocoa.h>
#import <UserNotifications/UserNotifications.h>
#import <dispatch/dispatch.h>
#import <objc/runtime.h>
#import <stdlib.h>
#import <string.h>
// goTrayMenuClick is exported from tray_darwin.go via cgo's //export.
// _cgo_export.h is only generated in cgo's temporary build directory and does not
// exist in the source directory; including it directly makes the IDE/clangd
// report file not found — so use an extern declaration instead, and at real build
// time the linker resolves the symbol from cgo's generated bridge code.
extern void goTrayMenuClick(int tag);

@interface TrayDelegate : NSObject
@end

@implementation TrayDelegate
- (void)menuItemClicked:(id)sender {
    NSInteger tag = [(NSMenuItem *)sender tag];
    goTrayMenuClick((int)tag);
}
@end

static TrayDelegate *delegate = NULL;
static NSStatusItem *statusItem = NULL;

void createTray(void *iconData, int iconLen) {
	dispatch_async(dispatch_get_main_queue(), ^{
		static dispatch_once_t once;
		dispatch_once(&once, ^{
			delegate = [[TrayDelegate alloc] init];
		});

		statusItem = [[NSStatusBar systemStatusBar] statusItemWithLength:NSVariableStatusItemLength];

		if (iconData != NULL && iconLen > 0) {
			NSData *data = [NSData dataWithBytes:iconData length:(NSUInteger)iconLen];
			NSImage *img = [[NSImage alloc] initWithData:data];
			if (img) {
				[img setTemplate:YES];
				[statusItem.button setImage:img];
			}
		}
		if (statusItem.button.title.length == 0 && statusItem.button.image == nil) {
			[statusItem.button setTitle:@"S"];
		}
		[statusItem.button setToolTip:@"SeasAGI - 本地大模型通道切换客户端"];
		[statusItem setMenu:[[NSMenu alloc] init]];
	});
}

// ponytail: the nil check must be inside the dispatch block — statusItem is
// asynchronously assigned by createTray on the main queue, so a synchronous check
// on the calling thread will almost always still see NULL and silently drop all
// menu items. The main queue's FIFO ordering guarantees createTray's block runs
// before this block.
void addTrayItem(const char *title, int tag, int isSeparator, int isChecked) {
	// title's lifetime only extends to this function's return — the Go side
	// (C.CString + C.free) frees the original memory immediately after returning,
	// while the dispatch block runs later, so reading title directly is a
	// use-after-free: macOS malloc writes the free-list pointer at the start of the
	// freed block, turning the title into garbage bytes, which makes
	// stringWithUTF8String: return nil, and initWithTitle:nil then throws
	// NSInternalInconsistencyException and terminates the process (the root cause
	// of the startup crash). Must strdup a copy synchronously first, and release it
	// right after converting to NSString inside the block.
	char *copy = (title != NULL) ? strdup(title) : NULL;
	dispatch_async(dispatch_get_main_queue(), ^{
		NSString *label = nil;
		if (copy != NULL) {
			label = [NSString stringWithUTF8String:copy];
			free(copy);
		}
		if (statusItem == nil) return;
		if (isSeparator) {
			[statusItem.menu addItem:[NSMenuItem separatorItem]];
		} else {
			NSMenuItem *mi = [[NSMenuItem alloc] initWithTitle:(label != nil ? label : @"") action:@selector(menuItemClicked:) keyEquivalent:@""];
			[mi setTag:tag];
			[mi setTarget:delegate];
			if (isChecked) {
				[mi setState:NSControlStateValueOn];
			}
			[statusItem.menu addItem:mi];
		}
	});
}

void clearTrayMenu() {
	dispatch_async(dispatch_get_main_queue(), ^{
		if (statusItem == nil) return;
		[statusItem.menu removeAllItems];
	});
}

// P3-23: show a system notification the first time a given source tool is
// intercepted. Same as addTrayItem, it must strdup before returning — the Go
// side's C.CString is freed immediately after returning, while the block runs
// later, so reading the parameters directly is a use-after-free.
void showTrayNotification(const char *title, const char *body) {
	char *tCopy = (title != NULL) ? strdup(title) : NULL;
	char *bCopy = (body != NULL) ? strdup(body) : NULL;
	dispatch_async(dispatch_get_main_queue(), ^{
		NSString *t = nil;
		NSString *b = nil;
		if (tCopy != NULL) { t = [NSString stringWithUTF8String:tCopy]; free(tCopy); }
		if (bCopy != NULL) { b = [NSString stringWithUTF8String:bCopy]; free(bCopy); }
		// UserNotifications (the NSUserNotification replacement,
		// deprecated since macOS 11) requires a bundle identifier:
		// currentNotificationCenter raises without one, so skip
		// silently in unbundled contexts such as test binaries.
		// The framework exists since macOS 10.14 while the app's
		// deployment target is 10.13, hence the @available guard:
		// it keeps the compiler honest about the version split.
		// (cgo's flag policy rejects -weak_framework in both its
		// bare and -Wl forms, so the framework is strong-linked;
		// macOS 10.13 is from 2017 and below the practical floor
		// of the Wails webview anyway.)
		if (@available(macOS 10.14, *)) {
			if ([[NSBundle mainBundle] bundleIdentifier] == nil) {
				return;
			}
			UNUserNotificationCenter *center = [UNUserNotificationCenter currentNotificationCenter];
			// Authorization is a one-time system prompt; the request
			// is only added from the completion handler so the first
			// notification is not raced ahead of the user's answer.
			[center requestAuthorizationWithOptions:(UNAuthorizationOptionAlert | UNAuthorizationOptionSound)
			                      completionHandler:^(BOOL granted, NSError *error) {
				if (!granted) {
					return;
				}
				UNMutableNotificationContent *content = [[UNMutableNotificationContent alloc] init];
				content.title = (t != nil ? t : @"SeasAGI");
				if (b != nil) {
					content.body = b;
				}
				UNNotificationRequest *request = [UNNotificationRequest requestWithIdentifier:[[NSUUID UUID] UUIDString]
				                                                                        content:content
				                                                                        trigger:nil];
				[center addNotificationRequest:request withCompletionHandler:nil];
			}];
		}
	});
}

// ponytail: all reads and writes of statusItem must be funneled to the main queue
// — previously it was set to nil synchronously on the calling thread, creating a
// data race with reads in main-queue blocks; the main queue's FIFO also ensures
// menu operations already enqueued before destruction still run safely, and those
// enqueued after destruction naturally become no-ops.
void destroyTray() {
	dispatch_async(dispatch_get_main_queue(), ^{
		if (statusItem == nil) return;
		[[NSStatusBar systemStatusBar] removeStatusItem:statusItem];
		statusItem = nil;
	});
}

// ponytail: Wails v2's AppDelegate does not implement applicationShouldHandleReopen
// — after closing the window becomes hiding (orderOut), clicking the Dock icon
// cannot bring the window back.
// A static @implementation AppDelegate (...) cannot be used: it would create a
// hard link dependency on _OBJC_CLASS_$_AppDelegate, so an ordinary go build/test
// (without wails desktop tags, not linking Wails' ObjC objects) reports an
// undefined symbol directly.
// Instead use runtime class_addMethod to attach dynamically: zero link-time
// dependency; when there is no AppDelegate class in the process (e.g. go test),
// it is naturally a no-op; and it will not override a future built-in Wails
// implementation.
extern void goTrayReopen(void);

static BOOL seasagiReopen(id self, SEL _cmd, NSApplication *sender, BOOL flag) {
	// flag = YES means a visible window already exists; hand it back to the
	// system's default behavior
	if (!flag) {
		goTrayReopen();
	}
	return YES;
}

__attribute__((constructor))
static void seasagiInstallReopenHandler(void) {
	Class cls = objc_getClass("AppDelegate");
	if (cls == NULL) return;
	SEL sel = @selector(applicationShouldHandleReopen:hasVisibleWindows:);
	if (class_getInstanceMethod(cls, sel) != NULL) return;
	class_addMethod(cls, sel, (IMP)seasagiReopen, "B@:@B");
}