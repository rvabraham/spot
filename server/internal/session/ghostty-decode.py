"""Validate a complete persisted payload with upstream libghostty-vt."""
import ctypes as c
import sys

def decode(library, payload):
    lib = c.CDLL(library)
    ptr, size = c.c_void_p, c.c_size_t
    apis = {}
    for name, args, result in (
        ("snapshot_decoder_new_buf", (ptr, c.POINTER(ptr), ptr, size), c.c_int),
        ("snapshot_decoder_ready", (ptr, c.POINTER(ptr)), c.c_int),
        ("snapshot_decoder_next", (ptr,), c.c_int),
        ("snapshot_decoder_get", (ptr, c.c_int, ptr), c.c_int),
        ("snapshot_decoder_free", (ptr,), None),
        ("terminal_free", (ptr,), None),
    ):
        fn = getattr(lib, "ghostty_" + name)
        fn.argtypes, fn.restype = args, result
        apis[name] = fn
    storage = c.create_string_buffer(payload)
    decoder, terminal = ptr(), ptr()
    if apis["snapshot_decoder_new_buf"](None, c.byref(decoder), storage, len(payload)):
        raise ValueError("could not start snapshot decoder")
    try:
        if apis["snapshot_decoder_ready"](decoder, c.byref(terminal)):
            raise ValueError("snapshot did not reach READY")
        while (result := apis["snapshot_decoder_next"](decoder)) == 0:
            pass
        offset = size()
        if (result != -4 or apis["snapshot_decoder_get"](decoder, 2, c.byref(offset))
                or offset.value != len(payload)):
            raise ValueError("snapshot must end at FINISH")
    finally:
        apis["snapshot_decoder_free"](decoder)
        if terminal:
            apis["terminal_free"](terminal)

if __name__ == "__main__":
    decode(sys.argv[1], sys.stdin.buffer.read())
