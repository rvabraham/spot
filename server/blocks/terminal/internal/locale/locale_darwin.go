//go:build cgo

package locale

/*
#cgo LDFLAGS: -framework CoreFoundation
#include <CoreFoundation/CoreFoundation.h>
static int preferred_locale(char *out, size_t n) {
	CFLocaleRef locale = CFLocaleCopyCurrent();
	int ok = CFStringGetCString(CFLocaleGetIdentifier(locale), out, n, kCFStringEncodingUTF8);
	CFRelease(locale);
	return ok;
}
*/
import "C"

import "strings"

func localeCandidates() []string {
	var buf [128]C.char
	if C.preferred_locale(&buf[0], C.size_t(len(buf))) != 0 {
		name, _, _ := strings.Cut(C.GoString(&buf[0]), "@")
		if name != "" {
			return []string{name + ".UTF-8", "en_US.UTF-8"}
		}
	}
	return []string{"en_US.UTF-8"}
}
