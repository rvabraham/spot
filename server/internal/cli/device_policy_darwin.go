package cli

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"unsafe"

	"github.com/ebitengine/purego"
)

const (
	policyProfileDomain = "com.rvabraham.spot"
	policyProfileKey    = "SpotDevicePolicy"
	policyProfilePath   = policyProfileDomain + ":" + policyProfileKey
)

func readProfilePolicy() (policyStore, []byte, error) {
	store := policyStore{Kind: "profile", Location: policyProfilePath}
	raw, forced, err := forcedPolicyPreference()
	if !forced && err == nil {
		return store, nil, os.ErrNotExist
	}
	if forced {
		store.Scope = "user"
		// The system plist identifies scope; only Core Foundation supplies the forced value.
		path := "/Library/Managed Preferences/" + policyProfileDomain + ".plist"
		if exec.Command("/usr/bin/plutil", "-extract", policyProfileKey, "xml1", "-o", "-", path).Run() == nil {
			store.Scope = "system"
		}
	}
	return store, raw, err
}

func forcedPolicyPreference() ([]byte, bool, error) {
	const utf8 = uint32(0x08000100)
	lib, err := purego.Dlopen("/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation", purego.RTLD_LOCAL|purego.RTLD_LAZY)
	if err != nil {
		return nil, false, err
	}
	defer purego.Dlclose(lib)
	var makeString func(uintptr, string, uint32) uintptr
	var release func(uintptr)
	var isForced func(uintptr, uintptr) bool
	var copyValue func(uintptr, uintptr) uintptr
	var typeID func(uintptr) uintptr
	var stringID func() uintptr
	var encode func(uintptr, uintptr, uint32, byte) uintptr
	var length func(uintptr) int
	var bytesPtr func(uintptr) unsafe.Pointer
	purego.RegisterLibFunc(&makeString, lib, "CFStringCreateWithCString")
	purego.RegisterLibFunc(&release, lib, "CFRelease")
	purego.RegisterLibFunc(&isForced, lib, "CFPreferencesAppValueIsForced")
	purego.RegisterLibFunc(&copyValue, lib, "CFPreferencesCopyAppValue")
	purego.RegisterLibFunc(&typeID, lib, "CFGetTypeID")
	purego.RegisterLibFunc(&stringID, lib, "CFStringGetTypeID")
	purego.RegisterLibFunc(&encode, lib, "CFStringCreateExternalRepresentation")
	purego.RegisterLibFunc(&length, lib, "CFDataGetLength")
	purego.RegisterLibFunc(&bytesPtr, lib, "CFDataGetBytePtr")
	key := makeString(0, policyProfileKey, utf8)
	defer release(key)
	domain := makeString(0, policyProfileDomain, utf8)
	defer release(domain)
	if !isForced(key, domain) {
		return nil, false, nil
	}
	value := copyValue(key, domain)
	if value == 0 {
		return nil, true, errors.New("the forced device policy is unavailable")
	}
	defer release(value)
	if typeID(value) != stringID() {
		return nil, true, fmt.Errorf("%s is a value that is not a string", policyProfilePath)
	}
	data := encode(0, value, utf8, 0)
	if data == 0 {
		return nil, true, errors.New("the device policy could not be encoded as UTF-8")
	}
	defer release(data)
	return append([]byte{}, unsafe.Slice((*byte)(bytesPtr(data)), length(data))...), true, nil
}
