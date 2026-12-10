//go:build amd64 || arm64

package audio

// WASAPI through COM, without cgo: each interface is a pointer to its
// vtable, and a method is the vtable's i-th function called with the
// object first. Everything runs on one OS thread, locked and joined to
// COM's multithreaded apartment, which also asks MMCSS to schedule it as
// "Pro Audio". The client is shared mode, event driven, 16-bit stereo at
// SampleRate (Windows converts to the engine's format and rate), with a
// buffer of wasapiBuffer.
//
// 64-bit only: Initialize takes two 64-bit durations, which a 32-bit
// syscall would have to split. 32-bit Windows plays through waveOut.

import (
	"fmt"
	"runtime"
	"sync"
	"sync/atomic"
	"syscall"
	"unsafe"
)

// wasapiBuffer is the device buffer asked for: 20 ms, two of the engine's
// usual 10 ms periods.
const wasapiBuffer = 20 * 1000 * 10 // in 100 ns units

var (
	ole32                       = syscall.NewLazyDLL("ole32.dll")
	procCoInitializeEx          = ole32.NewProc("CoInitializeEx")
	procCoUninitialize          = ole32.NewProc("CoUninitialize")
	procCoCreateInstance        = ole32.NewProc("CoCreateInstance")
	kernel32                    = syscall.NewLazyDLL("kernel32.dll")
	procCreateEventW            = kernel32.NewProc("CreateEventW")
	procWaitForSingleObject     = kernel32.NewProc("WaitForSingleObject")
	procCloseHandle             = kernel32.NewProc("CloseHandle")
	avrt                        = syscall.NewLazyDLL("avrt.dll")
	procAvSetMmThreadCharacter  = avrt.NewProc("AvSetMmThreadCharacteristicsW")
	procAvRevertMmThreadCharact = avrt.NewProc("AvRevertMmThreadCharacteristics")
)

type guid struct {
	d1     uint32
	d2, d3 uint16
	d4     [8]byte
}

var (
	clsidMMDeviceEnumerator = guid{0xBCDE0395, 0xE52F, 0x467C, [8]byte{0x8E, 0x3D, 0xC4, 0x57, 0x92, 0x91, 0x69, 0x2E}}
	iidIMMDeviceEnumerator  = guid{0xA95664D2, 0x9614, 0x4F35, [8]byte{0xA7, 0x46, 0xDE, 0x8D, 0xB6, 0x36, 0x17, 0xE6}}
	iidIAudioClient         = guid{0x1CB9AD4C, 0xDBFA, 0x4C32, [8]byte{0xB1, 0x78, 0xC2, 0xF5, 0x68, 0xA7, 0x03, 0xB2}}
	iidIAudioRenderClient   = guid{0xF294ACFC, 0x3146, 0x4483, [8]byte{0xA7, 0xBF, 0xAD, 0xDC, 0xA7, 0xC2, 0x60, 0xE2}}
)

const (
	clsctxAll                   = 0x17
	eRender, eConsole           = 0, 0
	sharedMode                  = 0
	streamFlagsEventCallback    = 0x00040000
	streamFlagsAutoConvertPCM   = 0x80000000
	streamFlagsSrcDefaultQualty = 0x08000000
	hrDeviceInvalidated         = 0x88890004 // AUDCLNT_E_DEVICE_INVALIDATED
	hrServiceNotRunning         = 0x88890010 // AUDCLNT_E_SERVICE_NOT_RUNNING
	hrResourcesInvalidated      = 0x88890026 // AUDCLNT_E_RESOURCES_INVALIDATED
)

// The vtable slots used (IUnknown's three come first in each).
const (
	slotRelease                     = 2
	slotEnumGetDefaultAudioEndpoint = 4
	slotDeviceActivate              = 3
	slotClientInitialize            = 3
	slotClientGetBufferSize         = 4
	slotClientGetCurrentPadding     = 6
	slotClientStart                 = 10
	slotClientStop                  = 11
	slotClientSetEventHandle        = 13
	slotClientGetService            = 14
	slotRenderGetBuffer             = 3
	slotRenderReleaseBuffer         = 4
)

// method is the function in slot of a COM object's vtable. Calls go
// straight to syscall.SyscallN with the object first, so the pointers
// converted to uintptr in its arguments stay valid for the call (the
// compiler keeps them so only for a direct call).
func method(obj unsafe.Pointer, slot int) uintptr {
	return (*(**[16]uintptr)(obj))[slot]
}

func comRelease(obj unsafe.Pointer) {
	if obj != nil {
		syscall.SyscallN(method(obj, slotRelease), uintptr(obj))
	}
}

// hresult turns a failed HRESULT into an error naming the call.
func hresult(call string, r uintptr) error {
	if int32(r) >= 0 {
		return nil
	}
	switch uint32(r) {
	case hrDeviceInvalidated, hrServiceNotRunning, hrResourcesInvalidated:
		return errDeviceLost // reopen: the endpoint, or the service behind it, went away
	}
	return fmt.Errorf("audio: wasapi %s: 0x%08x", call, uint32(r))
}

// winDevice is a shared-mode, event-driven render client on the default
// endpoint.
type winDevice struct {
	enum, dev, client, render unsafe.Pointer
	event                     uintptr
	frames                    uint32
	gen                       int64 // defaultGen when opened
	notifying                 bool  // the notification client is registered
}

// openWinDevice opens the default endpoint (COM initialised on this
// thread).
func openWinDevice() (wasapiDevice, error) {
	w := &winDevice{}
	fail := func(err error) (wasapiDevice, error) {
		w.close()
		return nil, err
	}
	r, _, _ := procCoCreateInstance.Call(uintptr(unsafe.Pointer(&clsidMMDeviceEnumerator)), 0, clsctxAll,
		uintptr(unsafe.Pointer(&iidIMMDeviceEnumerator)), uintptr(unsafe.Pointer(&w.enum)))
	if err := hresult("CoCreateInstance", r); err != nil {
		return fail(err)
	}
	// Told of default changes from now on; counted from here.
	w.gen = defaultGen.Load()
	if r, _, _ := syscall.SyscallN(method(w.enum, slotEnumRegisterNotify), uintptr(w.enum), uintptr(notifier())); int32(r) >= 0 {
		w.notifying = true
	}
	r, _, _ = syscall.SyscallN(method(w.enum, slotEnumGetDefaultAudioEndpoint), uintptr(w.enum), eRender, eConsole, uintptr(unsafe.Pointer(&w.dev)))
	if err := hresult("GetDefaultAudioEndpoint", r); err != nil {
		return fail(err)
	}
	r, _, _ = syscall.SyscallN(method(w.dev, slotDeviceActivate), uintptr(w.dev), uintptr(unsafe.Pointer(&iidIAudioClient)), clsctxAll, 0, uintptr(unsafe.Pointer(&w.client)))
	if err := hresult("Activate", r); err != nil {
		return fail(err)
	}
	fx := waveFormatEx{
		formatTag:      1, // WAVE_FORMAT_PCM
		channels:       2,
		samplesPerSec:  SampleRate,
		bitsPerSample:  16,
		blockAlign:     4,
		avgBytesPerSec: SampleRate * 4,
	}
	flags := uintptr(streamFlagsEventCallback | streamFlagsAutoConvertPCM | streamFlagsSrcDefaultQualty)
	r, _, _ = syscall.SyscallN(method(w.client, slotClientInitialize), uintptr(w.client), sharedMode, flags, wasapiBuffer, 0, uintptr(unsafe.Pointer(&fx)), 0)
	if err := hresult("Initialize", r); err != nil {
		return fail(err)
	}
	ev, _, _ := procCreateEventW.Call(0, 0, 0, 0)
	if ev == 0 {
		return fail(fmt.Errorf("audio: wasapi CreateEvent failed"))
	}
	w.event = ev
	r, _, _ = syscall.SyscallN(method(w.client, slotClientSetEventHandle), uintptr(w.client), w.event)
	if err := hresult("SetEventHandle", r); err != nil {
		return fail(err)
	}
	r, _, _ = syscall.SyscallN(method(w.client, slotClientGetBufferSize), uintptr(w.client), uintptr(unsafe.Pointer(&w.frames)))
	if err := hresult("GetBufferSize", r); err != nil {
		return fail(err)
	}
	r, _, _ = syscall.SyscallN(method(w.client, slotClientGetService), uintptr(w.client), uintptr(unsafe.Pointer(&iidIAudioRenderClient)), uintptr(unsafe.Pointer(&w.render)))
	if err := hresult("GetService", r); err != nil {
		return fail(err)
	}
	return w, nil
}

func (w *winDevice) bufferFrames() uint32 { return w.frames }

func (w *winDevice) padding() (uint32, error) {
	var pad uint32
	r, _, _ := syscall.SyscallN(method(w.client, slotClientGetCurrentPadding), uintptr(w.client), uintptr(unsafe.Pointer(&pad)))
	return pad, hresult("GetCurrentPadding", r)
}

func (w *winDevice) fill(frames []int16) error {
	n := uint32(len(frames) / 2)
	var p *int16
	r, _, _ := syscall.SyscallN(method(w.render, slotRenderGetBuffer), uintptr(w.render), uintptr(n), uintptr(unsafe.Pointer(&p)))
	if err := hresult("GetBuffer", r); err != nil {
		return err
	}
	copy(unsafe.Slice(p, len(frames)), frames)
	r, _, _ = syscall.SyscallN(method(w.render, slotRenderReleaseBuffer), uintptr(w.render), uintptr(n), 0)
	return hresult("ReleaseBuffer", r)
}

func (w *winDevice) start() error {
	r, _, _ := syscall.SyscallN(method(w.client, slotClientStart), uintptr(w.client))
	return hresult("Start", r)
}

// wait calls WaitForSingleObject directly (Proc.Call would allocate its
// arguments on every block).
func (w *winDevice) wait(ms uint32) {
	syscall.SyscallN(procWaitForSingleObject.Addr(), w.event, uintptr(ms))
}

func (w *winDevice) defaultChanged() bool { return defaultGen.Load() != w.gen }

func (w *winDevice) close() {
	if w.client != nil {
		syscall.SyscallN(method(w.client, slotClientStop), uintptr(w.client))
	}
	if w.notifying {
		syscall.SyscallN(method(w.enum, slotEnumUnregisterNotify), uintptr(w.enum), uintptr(notifier()))
		w.notifying = false
	}
	comRelease(w.render)
	comRelease(w.client)
	comRelease(w.dev)
	comRelease(w.enum)
	w.render, w.client, w.dev, w.enum = nil, nil, nil, nil
	if w.event != 0 {
		procCloseHandle.Call(w.event)
		w.event = 0
	}
}

// openWASAPI starts the device thread and opens the default endpoint on
// it; the thread then serves the backend until it is closed.
func openWASAPI() (backend, error) {
	if err := procCoCreateInstance.Find(); err != nil {
		return nil, err
	}
	if err := procWaitForSingleObject.Find(); err != nil {
		return nil, err
	}
	opened := make(chan error, 1)
	var b *wasapiBackend
	go func() {
		// Locked for good: the thread carries COM and MMCSS state, and
		// returning without unlocking ends it rather than handing it on.
		runtime.LockOSThread()
		if r, _, _ := procCoInitializeEx.Call(0, 0); int32(r) < 0 { // COINIT_MULTITHREADED
			opened <- fmt.Errorf("audio: wasapi CoInitializeEx: 0x%08x", uint32(r))
			return
		}
		defer procCoUninitialize.Call()
		if procAvSetMmThreadCharacter.Find() == nil {
			var task uint32
			name, _ := syscall.UTF16PtrFromString("Pro Audio")
			if h, _, _ := procAvSetMmThreadCharacter.Call(uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(&task))); h != 0 {
				defer procAvRevertMmThreadCharact.Call(h)
			}
		}
		dev, err := openWinDevice()
		if err != nil {
			opened <- err
			return
		}
		b = newWASAPI(dev, openWinDevice)
		opened <- nil
		b.serve()
	}()
	if err := <-opened; err != nil {
		return nil, err
	}
	return b, nil
}

// Default-device changes: an IMMNotificationClient, made in Go (a vtable
// of callbacks), registered with each endpoint's enumerator. Windows calls
// it on a thread of its own; it only counts the changes of the default
// render device, and a winDevice opened at an earlier count is told to
// give way to the new default (defaultChanged).

var (
	defaultGen   atomic.Int64 // default render device changes seen
	notifyOnce   sync.Once
	notifyVtbl   [8]uintptr
	notifyClient struct{ vtbl *[8]uintptr } // the COM object Windows holds
)

var (
	iidIUnknown              = guid{0x00000000, 0x0000, 0x0000, [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}
	iidIMMNotificationClient = guid{0x7991EEC9, 0x7E89, 0x4D85, [8]byte{0x83, 0x90, 0x6C, 0x70, 0x3C, 0xEC, 0x60, 0xC0}}
)

const (
	slotEnumRegisterNotify   = 6
	slotEnumUnregisterNotify = 7
	eNoInterface             = 0x80004002
)

// notifier is the notification client, its vtable made once.
func notifier() unsafe.Pointer {
	notifyOnce.Do(func() {
		notifyVtbl = [8]uintptr{
			syscall.NewCallback(func(this, riid, ppv uintptr) uintptr { // QueryInterface
				out := *(**uintptr)(unsafe.Pointer(&ppv))
				id := *(**guid)(unsafe.Pointer(&riid))
				if *id == iidIUnknown || *id == iidIMMNotificationClient {
					*out = this
					return 0
				}
				*out = 0
				return eNoInterface
			}),
			syscall.NewCallback(func(this uintptr) uintptr { return 1 }), // AddRef: a static object
			syscall.NewCallback(func(this uintptr) uintptr { return 1 }), // Release
			syscall.NewCallback(func(this, id, state uintptr) uintptr { return 0 }),
			syscall.NewCallback(func(this, id uintptr) uintptr { return 0 }),
			syscall.NewCallback(func(this, id uintptr) uintptr { return 0 }),
			syscall.NewCallback(func(this, flow, role, id uintptr) uintptr { // OnDefaultDeviceChanged
				if flow == eRender && role == eConsole {
					defaultGen.Add(1)
				}
				return 0
			}),
			syscall.NewCallback(func(this, id, key uintptr) uintptr { return 0 }), // OnPropertyValueChanged (the 20-byte PROPERTYKEY comes by reference)
		}
		notifyClient.vtbl = &notifyVtbl
	})
	return unsafe.Pointer(&notifyClient)
}
