//go:build (darwin || linux || freebsd) && cgo

package locale

/*
#include <locale.h>
#include <stdlib.h>
#ifdef __APPLE__
#include <xlocale.h>
#endif
static int supported(int mask, const char *name) {
	locale_t locale = newlocale(mask, name, (locale_t)0);
	if (!locale) return 0;
	freelocale(locale);
	return 1;
}
*/
import "C"

import (
	"strings"
	"unsafe"
)

func probeLocale(category, name string) bool {
	if strings.ContainsRune(name, 0) {
		return false
	}
	mask := C.int(C.LC_ALL_MASK)
	switch category {
	case "LC_COLLATE":
		mask = C.LC_COLLATE_MASK
	case "LC_CTYPE":
		mask = C.LC_CTYPE_MASK
	case "LC_MESSAGES":
		mask = C.LC_MESSAGES_MASK
	case "LC_MONETARY":
		mask = C.LC_MONETARY_MASK
	case "LC_NUMERIC":
		mask = C.LC_NUMERIC_MASK
	case "LC_TIME":
		mask = C.LC_TIME_MASK
	}
	n := C.CString(name)
	defer C.free(unsafe.Pointer(n))
	return C.supported(mask, n) != 0
}
