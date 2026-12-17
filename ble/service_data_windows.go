package ble

import (
	"errors"
	"fmt"
	"runtime"
	"syscall"
	"unsafe"

	"github.com/go-ole/go-ole"
	"github.com/saltosystems/winrt-go"
	"github.com/saltosystems/winrt-go/windows/devices/bluetooth/advertisement"
	"github.com/saltosystems/winrt-go/windows/foundation"
	"github.com/saltosystems/winrt-go/windows/storage/streams"
	"golang.org/x/sys/windows"
)

var roUninitialize = windows.NewLazySystemDLL("combase.dll").NewProc("RoUninitialize")

// tinygo.org/x/bluetooth v0.17.0 omits service data on Windows. Observe
// both advertisements and scan responses during the same active scan.
func observeServiceData(record func(string, string, []byte)) (finish func() error, err error) {
	runtime.LockOSThread()
	var oleErr *ole.OleError
	// S_FALSE means the thread is already initialized and still needs balancing.
	if err = ole.RoInitialize(1); err != nil && (!errors.As(err, &oleErr) || oleErr.Code() != 1) {
		runtime.UnlockOSThread()
		return nil, err
	}
	var watcher *advertisement.BluetoothLEAdvertisementWatcher
	var handler *foundation.TypedEventHandler
	var token foundation.EventRegistrationToken
	var registered bool
	cleanup := func() {
		if registered {
			_ = watcher.RemoveReceived(token)
		}
		if handler != nil {
			handler.Release()
		}
		if watcher != nil {
			watcher.Release()
		}
		roUninitialize.Call()
		runtime.UnlockOSThread()
	}
	defer func() {
		if err != nil {
			cleanup()
		}
	}()
	watcher, err = advertisement.NewBluetoothLEAdvertisementWatcher()
	if err != nil {
		return nil, err
	}
	if err = watcher.SetScanningMode(advertisement.BluetoothLEScanningModeActive); err != nil {
		return nil, err
	}
	guid := winrt.ParameterizedInstanceGUID(foundation.GUIDTypedEventHandler,
		advertisement.SignatureBluetoothLEAdvertisementWatcher,
		advertisement.SignatureBluetoothLEAdvertisementReceivedEventArgs)
	handler = foundation.NewTypedEventHandler(ole.NewGUID(guid), func(_ *foundation.TypedEventHandler, _, arg unsafe.Pointer) {
		readServiceData((*advertisement.BluetoothLEAdvertisementReceivedEventArgs)(arg), record)
	})
	token, err = watcher.AddReceived(handler)
	if err != nil {
		return nil, err
	}
	registered = true
	if err = watcher.Start(); err != nil {
		return nil, err
	}
	// Start may succeed even if WinRT subsequently aborts the watcher.
	// Check before our own Stop so incomplete results cannot look like an empty scan.
	return func() error {
		defer cleanup()
		status, err := watcher.GetStatus()
		if err != nil {
			_ = watcher.Stop()
			return fmt.Errorf("读取蓝牙 Service Data 监听状态失败: %w", err)
		}
		if status != advertisement.BluetoothLEAdvertisementWatcherStatusStarted {
			return fmt.Errorf("蓝牙 Service Data 监听提前停止 (WinRT 状态 %d)", status)
		}
		if err := watcher.Stop(); err != nil {
			return fmt.Errorf("停止蓝牙 Service Data 监听失败: %w", err)
		}
		return nil
	}, nil
}

func readServiceData(args *advertisement.BluetoothLEAdvertisementReceivedEventArgs, record func(string, string, []byte)) {
	a, err := args.GetBluetoothAddress()
	if err != nil {
		return
	}
	adv, err := args.GetAdvertisement()
	if err != nil || adv == nil {
		return
	}
	defer adv.Release()
	sections, err := adv.GetDataSections()
	if err != nil || sections == nil {
		return
	}
	defer sections.Release()
	size, err := sections.GetSize()
	if err != nil {
		return
	}
	for i := uint32(0); i < size; i++ {
		ptr, err := sections.GetAt(i)
		if err != nil || ptr == nil {
			continue
		}
		section := (*advertisement.BluetoothLEAdvertisementDataSection)(ptr)
		uuid, data, ok := serviceDataSection(section)
		section.Release()
		if ok {
			addr := fmt.Sprintf("%02x:%02x:%02x:%02x:%02x:%02x", byte(a>>40), byte(a>>32), byte(a>>24), byte(a>>16), byte(a>>8), byte(a))
			record(addr, uuid, data)
		}
	}
}

func serviceDataSection(section *advertisement.BluetoothLEAdvertisementDataSection) (string, []byte, bool) {
	kind, err := section.GetDataType()
	if err != nil || (kind != 0x16 && kind != 0x20 && kind != 0x21) {
		return "", nil, false
	}
	// winrt-go exposes GetDataType but does not wrap the Data getter.
	itf, err := section.QueryInterface(ole.NewGUID(advertisement.GUIDiBluetoothLEAdvertisementDataSection))
	if err != nil {
		return "", nil, false
	}
	defer itf.Release()
	type sectionVtbl struct {
		ole.IInspectableVtbl
		getType, putType, getData, putData uintptr
	}
	table := (*sectionVtbl)(unsafe.Pointer(itf.RawVTable))
	var buf *streams.IBuffer
	hr, _, _ := syscall.SyscallN(table.getData, uintptr(unsafe.Pointer(itf)), uintptr(unsafe.Pointer(&buf)))
	if hr != 0 || buf == nil {
		return "", nil, false
	}
	defer buf.Release()
	n, err := buf.GetLength()
	if err != nil || n < 2 || n > 254 {
		return "", nil, false
	}
	r, err := streams.DataReaderFromBuffer(buf)
	if err != nil {
		return "", nil, false
	}
	defer r.Release()
	b, err := r.ReadBytes(n)
	if err != nil {
		return "", nil, false
	}
	return decodeServiceData(kind, b)
}
