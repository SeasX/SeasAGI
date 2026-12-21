//go:build darwin

package tray

/*
#cgo CFLAGS: -x objective-c
#cgo LDFLAGS: -framework Cocoa -framework UserNotifications

#include <stdlib.h>

void createTray(void *iconData, int iconLen);
void addTrayItem(const char *title, int tag, int isSeparator, int isChecked);
void clearTrayMenu();
void destroyTray();
void showTrayNotification(const char *title, const char *body);
*/
import "C"
import (
	"strings"
	"sync"
	"unsafe"
)

var (
	menuMu       sync.Mutex
	menuByTag    = make(map[int]func())
	activeChanID string
	nextTag      int
	reopenFn     func()
)

//export goTrayMenuClick
func goTrayMenuClick(tag C.int) {
	menuMu.Lock()
	fn, ok := menuByTag[int(tag)]
	menuMu.Unlock()
	if ok && fn != nil {
		fn()
	}
}

// Called by the ObjC AppDelegate category (applicationShouldHandleReopen) on the
// main thread; its semantics match the tray "show window" item: bring up the
// main window.
//
//export goTrayReopen
func goTrayReopen() {
	menuMu.Lock()
	fn := reopenFn
	menuMu.Unlock()
	if fn != nil {
		fn()
	}
}

func setReopenHandler(fn func()) {
	menuMu.Lock()
	reopenFn = fn
	menuMu.Unlock()
}

func nextMenuTag(fn func()) int {
	menuMu.Lock()
	defer menuMu.Unlock()
	nextTag++
	menuByTag[nextTag] = fn
	return nextTag
}

func runPlatformTray(icon []byte) {
	if len(icon) == 0 {
		C.createTray(nil, 0)
	} else {
		C.createTray(unsafe.Pointer(&icon[0]), C.int(len(icon)))
	}
}

func stopPlatformTray() {
	C.destroyTray()
}

func rebuildPlatformMenu(showFn, quitFn func(), channels []ChannelInfo, onSwitch func(string)) {
	C.clearTrayMenu()

	// ponytail: nextTag increases monotonically and never resets — if an old menu
	// item is clicked before the async clearTrayMenu takes effect, the old tag
	// naturally misses in the new map (no-op) and will not trigger the new handler.
	menuMu.Lock()
	menuByTag = make(map[int]func())
	menuMu.Unlock()

	{
		tag := nextMenuTag(showFn)
		cTitle := C.CString("显示窗口")
		C.addTrayItem(cTitle, C.int(tag), 0, 0)
		C.free(unsafe.Pointer(cTitle))
	}

	{
		C.addTrayItem(nil, 0, 1, 0)
	}

	for _, ch := range channels {
		ch := ch
		label := ch.DisplayName
		if !ch.Enabled {
			label = label + " (已禁用)"
		}
		// ponytail: the local store may contain dirty data — invalid UTF-8 bytes
		// make ObjC's stringWithUTF8String: return nil (fallback see the nil guard
		// in tray_darwin.m), and an empty string makes the menu item completely
		// unrecognizable, so sanitize everything into a displayable placeholder here.
		label = strings.ToValidUTF8(label, "\uFFFD")
		if label == "" {
			label = "(未命名通道)"
		}
		menuMu.Lock()
		active := ch.ID == activeChanID
		menuMu.Unlock()
		checked := 0
		if active {
			checked = 1
		}
		tag := nextMenuTag(func() {
			if onSwitch != nil {
				onSwitch(ch.ID)
			}
			setActiveChannel(ch.ID)
		})
		cTitle := C.CString(label)
		C.addTrayItem(cTitle, C.int(tag), 0, C.int(checked))
		C.free(unsafe.Pointer(cTitle))
	}

	{
		C.addTrayItem(nil, 0, 1, 0)
	}

	{
		tag := nextMenuTag(func() {
			if quitFn != nil {
				quitFn()
			}
		})
		cTitle := C.CString("退出")
		C.addTrayItem(cTitle, C.int(tag), 0, 0)
		C.free(unsafe.Pointer(cTitle))
	}
}

func setActiveChannel(id string) {
	menuMu.Lock()
	activeChanID = id
	menuMu.Unlock()
}

// showPlatformNotification pops up a system notification via the
// UserNotifications framework (P3-23).
func showPlatformNotification(title, body string) {
	cTitle := C.CString(title)
	cBody := C.CString(body)
	C.showTrayNotification(cTitle, cBody)
	C.free(unsafe.Pointer(cTitle))
	C.free(unsafe.Pointer(cBody))
}
