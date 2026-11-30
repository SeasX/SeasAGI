//go:build darwin

package keychain

/*
#cgo LDFLAGS: -framework Security -framework CoreFoundation

#include <stdlib.h>
#include <stdio.h>
#include <string.h>
#include <Security/Security.h>

// kc_copy_error converts an OSStatus into a readable error string (the caller is responsible for freeing it).
static char *kc_copy_error(OSStatus status) {
	CFStringRef msg = SecCopyErrorMessageString(status, NULL);
	char *out = NULL;
	if (msg) {
		CFIndex maxLen = CFStringGetMaximumSizeForEncoding(CFStringGetLength(msg), kCFStringEncodingUTF8) + 1;
		out = (char *)malloc((size_t)maxLen);
		if (out && !CFStringGetCString(msg, out, maxLen, kCFStringEncodingUTF8)) {
			free(out);
			out = NULL;
		}
		CFRelease(msg);
	}
	if (!out) {
		out = (char *)malloc(32);
		if (out) {
			snprintf(out, 32, "OSStatus %d", (int)status);
		}
	}
	return out;
}

static CFMutableDictionaryRef kc_base_query(const char *service, const char *account) {
	CFMutableDictionaryRef q = CFDictionaryCreateMutable(NULL, 0, &kCFTypeDictionaryKeyCallBacks, &kCFTypeDictionaryValueCallBacks);
	if (!q) {
		return NULL;
	}
	CFStringRef svc = CFStringCreateWithCString(NULL, service, kCFStringEncodingUTF8);
	CFStringRef acc = CFStringCreateWithCString(NULL, account, kCFStringEncodingUTF8);
	CFDictionarySetValue(q, kSecClass, kSecClassGenericPassword);
	if (svc) {
		CFDictionarySetValue(q, kSecAttrService, svc);
		CFRelease(svc);
	}
	if (acc) {
		CFDictionarySetValue(q, kSecAttrAccount, acc);
		CFRelease(acc);
	}
	return q;
}

// kc_read returns 0=success, 1=item not found, -1=failure. The caller is responsible for freeing secret.
static int kc_read(const char *service, const char *account, char **out_secret, char **out_err) {
	*out_secret = NULL;
	*out_err = NULL;
	CFMutableDictionaryRef q = kc_base_query(service, account);
	if (!q) {
		*out_err = kc_copy_error(errSecAllocate);
		return -1;
	}
	CFDictionarySetValue(q, kSecReturnData, kCFBooleanTrue);
	CFDictionarySetValue(q, kSecMatchLimit, kSecMatchLimitOne);
	CFTypeRef result = NULL;
	OSStatus status = SecItemCopyMatching(q, &result);
	CFRelease(q);
	if (status == errSecItemNotFound) {
		return 1;
	}
	if (status != errSecSuccess) {
		*out_err = kc_copy_error(status);
		return -1;
	}
	if (result && CFGetTypeID(result) == CFDataGetTypeID()) {
		CFDataRef data = (CFDataRef)result;
		CFIndex len = CFDataGetLength(data);
		char *buf = (char *)malloc((size_t)len + 1);
		if (!buf) {
			CFRelease(result);
			*out_err = kc_copy_error(errSecAllocate);
			return -1;
		}
		memcpy(buf, CFDataGetBytePtr(data), (size_t)len);
		buf[len] = '\0';
		*out_secret = buf;
	}
	if (result) {
		CFRelease(result);
	}
	return 0;
}

// kc_write updates first, then adds if absent; the secret is never placed in command-line arguments under any circumstances.
static int kc_write(const char *service, const char *account, const char *secret, char **out_err) {
	*out_err = NULL;
	CFDataRef data = CFDataCreate(NULL, (const UInt8 *)secret, (CFIndex)strlen(secret));
	if (!data) {
		*out_err = kc_copy_error(errSecAllocate);
		return -1;
	}
	CFMutableDictionaryRef query = kc_base_query(service, account);
	if (!query) {
		CFRelease(data);
		*out_err = kc_copy_error(errSecAllocate);
		return -1;
	}
	CFMutableDictionaryRef attrs = CFDictionaryCreateMutable(NULL, 0, &kCFTypeDictionaryKeyCallBacks, &kCFTypeDictionaryValueCallBacks);
	if (!attrs) {
		CFRelease(data);
		CFRelease(query);
		*out_err = kc_copy_error(errSecAllocate);
		return -1;
	}
	CFDictionarySetValue(attrs, kSecValueData, data);
	OSStatus status = SecItemUpdate(query, attrs);
	if (status == errSecItemNotFound) {
		CFDictionarySetValue(query, kSecValueData, data);
		CFDictionarySetValue(query, kSecAttrAccessible, kSecAttrAccessibleAfterFirstUnlockThisDeviceOnly);
		status = SecItemAdd(query, NULL);
	}
	CFRelease(attrs);
	CFRelease(query);
	CFRelease(data);
	if (status != errSecSuccess) {
		*out_err = kc_copy_error(status);
		return -1;
	}
	return 0;
}

static int kc_remove(const char *service, const char *account, char **out_err) {
	*out_err = NULL;
	CFMutableDictionaryRef query = kc_base_query(service, account);
	if (!query) {
		*out_err = kc_copy_error(errSecAllocate);
		return -1;
	}
	OSStatus status = SecItemDelete(query);
	CFRelease(query);
	if (status == errSecSuccess || status == errSecItemNotFound) {
		return 0;
	}
	*out_err = kc_copy_error(status);
	return -1;
}
*/
import "C"

import (
	"fmt"
	"strings"
	"unsafe"
)

// macOS: call Security.framework (SecItem*) directly, so secrets exist only in process memory and the system keychain,
// and never appear in subprocess argv as `security -w <secret>` (CL-S4).

func cString(s string) *C.char {
	return C.CString(s)
}

func freeCString(p *C.char) {
	if p != nil {
		C.free(unsafe.Pointer(p))
	}
}

func cErrString(p *C.char) string {
	if p == nil {
		return "unknown keychain error"
	}
	return strings.TrimSpace(C.GoString(p))
}

// The raw Security.framework calls are indirected through injectable package-level
// variables (using unsafe.Pointer so tests never need cgo types) so that tests can
// supply an in-memory fake without touching the real system keychain. In production
// they still perform the actual cgo calls; behavior is unchanged.
var (
	kcReadRaw = func(cSvc, cKey unsafe.Pointer) (secret, errPtr unsafe.Pointer, rc int) {
		var s, e *C.char
		r := C.kc_read((*C.char)(cSvc), (*C.char)(cKey), &s, &e)
		return unsafe.Pointer(s), unsafe.Pointer(e), int(r)
	}
	kcWriteRaw = func(cSvc, cKey, cSecret unsafe.Pointer) (errPtr unsafe.Pointer, rc int) {
		var e *C.char
		r := C.kc_write((*C.char)(cSvc), (*C.char)(cKey), (*C.char)(cSecret), &e)
		return unsafe.Pointer(e), int(r)
	}
	kcRemoveRaw = func(cSvc, cKey unsafe.Pointer) (errPtr unsafe.Pointer, rc int) {
		var e *C.char
		r := C.kc_remove((*C.char)(cSvc), (*C.char)(cKey), &e)
		return unsafe.Pointer(e), int(r)
	}
)

func keychainRead(keyID string) (string, int, string) {
	cKey := cString(keyID)
	cSvc := cString(serviceName)
	defer freeCString(cKey)
	defer freeCString(cSvc)

	secretPtr, errPtr, rc := kcReadRaw(unsafe.Pointer(cSvc), unsafe.Pointer(cKey))
	defer freeCString((*C.char)(secretPtr))
	defer freeCString((*C.char)(errPtr))

	if rc != 0 {
		return "", rc, cErrString((*C.char)(errPtr))
	}
	if secretPtr == nil {
		return "", rc, ""
	}
	return C.GoString((*C.char)(secretPtr)), rc, ""
}

func keychainWrite(keyID, secret string) (int, string) {
	cKey := cString(keyID)
	cSvc := cString(serviceName)
	cSecret := cString(secret)
	defer freeCString(cKey)
	defer freeCString(cSvc)
	defer freeCString(cSecret)

	errPtr, rc := kcWriteRaw(unsafe.Pointer(cSvc), unsafe.Pointer(cKey), unsafe.Pointer(cSecret))
	defer freeCString((*C.char)(errPtr))
	if rc != 0 {
		return rc, cErrString((*C.char)(errPtr))
	}
	return rc, ""
}

func keychainRemove(keyID string) (int, string) {
	cKey := cString(keyID)
	cSvc := cString(serviceName)
	defer freeCString(cKey)
	defer freeCString(cSvc)

	errPtr, rc := kcRemoveRaw(unsafe.Pointer(cSvc), unsafe.Pointer(cKey))
	defer freeCString((*C.char)(errPtr))
	if rc != 0 {
		return rc, cErrString((*C.char)(errPtr))
	}
	return rc, ""
}

func platformGet(keyID string) (string, error) {
	secret, rc, errMsg := keychainRead(keyID)
	switch rc {
	case 1:
		return "", nil
	case 0:
		return strings.TrimSpace(secret), nil
	default:
		return "", fmt.Errorf("read keychain entry %s: %s", keyID, errMsg)
	}
}

func platformSave(keyID, secret string) error {
	rc, errMsg := keychainWrite(keyID, secret)
	if rc != 0 {
		return fmt.Errorf("save keychain entry %s: %s", keyID, errMsg)
	}
	return nil
}

func platformDelete(keyID string) error {
	rc, errMsg := keychainRemove(keyID)
	if rc != 0 {
		return fmt.Errorf("delete keychain entry %s: %s", keyID, errMsg)
	}
	return nil
}
