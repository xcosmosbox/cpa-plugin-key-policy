//go:build cshared

package main

/*
#include <stdint.h>
#include <stdlib.h>

typedef struct {
	void* ptr;
	size_t len;
} cliproxy_buffer;

typedef int (*cliproxy_host_call_fn)(void*, const char*, const uint8_t*, size_t, cliproxy_buffer*);
typedef void (*cliproxy_host_free_fn)(void*, size_t);

typedef struct {
	uint32_t abi_version;
	void* host_ctx;
	cliproxy_host_call_fn call;
	cliproxy_host_free_fn free_buffer;
} cliproxy_host_api;

typedef int (*cliproxy_plugin_call_fn)(char*, uint8_t*, size_t, cliproxy_buffer*);
typedef void (*cliproxy_plugin_free_fn)(void*, size_t);
typedef void (*cliproxy_plugin_shutdown_fn)(void);

typedef struct {
	uint32_t abi_version;
	cliproxy_plugin_call_fn call;
	cliproxy_plugin_free_fn free_buffer;
	cliproxy_plugin_shutdown_fn shutdown;
} cliproxy_plugin_api;

static cliproxy_host_api model_host;
static void set_model_host(const cliproxy_host_api* host) { model_host = *host; }
static int read_auth_models(cliproxy_buffer* out) {
    return model_host.call(model_host.host_ctx, "host.auth.models", (const uint8_t*)"{}", 2, out);
}
static void free_models(cliproxy_buffer out) { model_host.free_buffer(out.ptr, out.len); }
extern int cliproxyPluginCall(char*, uint8_t*, size_t, cliproxy_buffer*);
extern void cliproxyPluginFree(void*, size_t);
extern void cliproxyPluginShutdown(void);
*/
import "C"

import (
	"cpa-key-policy/internal/policy"
	"encoding/json"
	"errors"
	"unsafe"

	"cpa-key-policy/internal/plugin"
)

var app = plugin.NewApp()

func main() {}

// Read only credential identifiers, providers and advertised model names.
func readAccountModels() ([]policy.AccountModels, error) {
	var buf C.cliproxy_buffer
	rc := C.read_auth_models(&buf)
	if buf.ptr == nil {
		return nil, errors.New("account catalog unavailable")
	}
	defer C.free_models(buf)
	if rc != 0 || uint64(buf.len) > 32<<20 {
		return nil, errors.New("account catalog unavailable")
	}
	var result struct {
		OK     bool `json:"ok"`
		Result struct {
			Accounts []policy.AccountModels `json:"credentials"`
		} `json:"result"`
	}
	if err := json.Unmarshal(C.GoBytes(buf.ptr, C.int(buf.len)), &result); err != nil || !result.OK || result.Result.Accounts == nil {
		return nil, errors.New("invalid account catalog")
	}
	return result.Result.Accounts, nil
}

//export cliproxy_plugin_init
func cliproxy_plugin_init(host *C.cliproxy_host_api, api *C.cliproxy_plugin_api) C.int {
	if api == nil || host == nil || host.abi_version != 1 || host.call == nil || host.free_buffer == nil {
		return 1
	}
	C.set_model_host(host)
	app.SetAccountSource(readAccountModels)
	api.abi_version = C.uint32_t(plugin.ABIVersion)
	api.call = C.cliproxy_plugin_call_fn(C.cliproxyPluginCall)
	api.free_buffer = C.cliproxy_plugin_free_fn(C.cliproxyPluginFree)
	api.shutdown = C.cliproxy_plugin_shutdown_fn(C.cliproxyPluginShutdown)
	return 0
}

//export cliproxyPluginCall
func cliproxyPluginCall(method *C.char, request *C.uint8_t, requestLen C.size_t, response *C.cliproxy_buffer) C.int {
	if response != nil {
		response.ptr = nil
		response.len = 0
	}
	if method == nil {
		writeResponse(response, plugin.ErrorEnvelope("invalid_method", "method is required", 400))
		return 1
	}
	var requestBytes []byte
	if request != nil && requestLen > 0 {
		requestBytes = C.GoBytes(unsafe.Pointer(request), C.int(requestLen))
	}
	raw, err := app.HandleMethod(C.GoString(method), requestBytes)
	if err != nil {
		writeResponse(response, plugin.ErrorEnvelope("plugin_error", err.Error(), 500))
		return 1
	}
	writeResponse(response, raw)
	return 0
}

//export cliproxyPluginFree
func cliproxyPluginFree(ptr unsafe.Pointer, _ C.size_t) {
	if ptr != nil {
		C.free(ptr)
	}
}

//export cliproxyPluginShutdown
func cliproxyPluginShutdown() {
	app.Shutdown()
}

func writeResponse(response *C.cliproxy_buffer, raw []byte) {
	if response == nil || len(raw) == 0 {
		return
	}
	ptr := C.CBytes(raw)
	if ptr == nil {
		return
	}
	response.ptr = ptr
	response.len = C.size_t(len(raw))
}
