package capture

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dawbarton/sermon-companion/internal/config"
	"github.com/dawbarton/sermon-companion/internal/store"
)

// The devices on the church computer: two capture cards of the same model,
// told apart only by the names given to them in Windows.
func churchDevices() []Device {
	return []Device{
		{ID: "new-desk", Name: "Mixing desk (USB3.0 Capture)"},
		{ID: "usb-mic", Name: "Microphone (5- USB Audio Device)", IsDefault: true},
		{ID: "stage", Name: "Stage HDMI (3- USB3.0 Capture)"},
	}
}

func TestMatchDeviceFindsTheOneNamedDevice(t *testing.T) {
	device, err := MatchDevice(churchDevices(), "mixing DESK")
	if err != nil {
		t.Fatal(err)
	}
	if device.ID != "new-desk" {
		t.Fatalf("matched %q", device.ID)
	}
}

func TestMatchDeviceRefusesToGuess(t *testing.T) {
	if _, err := MatchDevice(churchDevices(), "USB3.0 Capture"); err == nil || !strings.Contains(err.Error(), "more specific") {
		t.Fatalf("ambiguous match gave %v", err)
	}
	if _, err := MatchDevice(churchDevices(), "Pulpit"); err == nil {
		t.Fatal("a name no device has was matched")
	}
	if _, err := MatchDevice(churchDevices(), "  "); err == nil {
		t.Fatal("an empty match was accepted")
	}
}

// recoveryManager is a manager whose saved device, "Mixing desk" under its old
// identifier, is no longer listed.
func recoveryManager(t *testing.T, match string, devices []Device) (*Manager, *config.Settings) {
	t.Helper()
	sessions, err := store.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	c := config.DefaultConfig()
	c.Capture.Backend = "miniaudio"
	c.Capture.DeviceID, c.Capture.Device, c.Capture.DeviceMatch = "old-desk", "Mixing desk (USB3.0 Capture)", match
	path := filepath.Join(t.TempDir(), "config.json")
	settings := config.NewSettings(path, c)
	manager := New(settings, sessions)
	manager.listDevices = func(config.Config) ([]Device, error) { return devices, nil }
	return manager, settings
}

func TestRecordingStartsOnTheRecoveredDevice(t *testing.T) {
	manager, settings := recoveryManager(t, "Mixing desk", churchDevices())
	active := newControlledCapture()
	var used config.Config
	manager.startNative = func(c config.Config, _ string, _ *os.File) (activeCapture, error) {
		used = c
		return active, nil
	}
	if _, err := manager.Start("Recovery test"); err != nil {
		t.Fatal(err)
	}
	// Stop waits for the recording to be saved, which must finish before the
	// test's temporary folder is removed.
	defer func() { _, _ = manager.Stop() }()
	if used.Capture.DeviceID != "new-desk" || used.Capture.Device != "Mixing desk (USB3.0 Capture)" {
		t.Fatalf("recording used %q (%q)", used.Capture.DeviceID, used.Capture.Device)
	}
	saved, err := config.LoadSettings(settings.Path())
	if err != nil {
		t.Fatal(err)
	}
	if got := saved.Get().Capture; got.DeviceID != "new-desk" || got.DeviceMatch != "Mixing desk" {
		t.Fatalf("config.json holds id %q, match %q", got.DeviceID, got.DeviceMatch)
	}
}

func TestRecoveryLeavesAPresentDeviceAlone(t *testing.T) {
	devices := append(churchDevices(), Device{ID: "old-desk", Name: "Mixing desk (USB3.0 Capture)"})
	manager, settings := recoveryManager(t, "Stage HDMI", devices)
	if changed, err := manager.RecoverDevice(nil); changed || err != nil {
		t.Fatalf("changed %v, err %v", changed, err)
	}
	if id := settings.Get().Capture.DeviceID; id != "old-desk" {
		t.Fatalf("device replaced by %q", id)
	}
}

func TestRecoveryDoesNotGuessBetweenIdenticalCards(t *testing.T) {
	manager, settings := recoveryManager(t, "USB3.0 Capture", churchDevices())
	if changed, err := manager.RecoverDevice(nil); changed || err == nil {
		t.Fatalf("changed %v, err %v", changed, err)
	}
	if id := settings.Get().Capture.DeviceID; id != "old-desk" {
		t.Fatalf("device replaced by %q", id)
	}
}

func TestRecoveryKeepsADeviceChosenMeanwhile(t *testing.T) {
	manager, settings := recoveryManager(t, "Mixing desk", churchDevices())
	// The operator chooses a device in the dock while the devices are listed.
	manager.listDevices = func(config.Config) ([]Device, error) {
		_, err := settings.Update(func(c *config.Config) error {
			c.Capture.DeviceID, c.Capture.Device = "stage", "Stage HDMI (3- USB3.0 Capture)"
			return nil
		})
		return churchDevices(), err
	}
	if changed, err := manager.RecoverDevice(nil); changed || err != nil {
		t.Fatalf("changed %v, err %v", changed, err)
	}
	if id := settings.Get().Capture.DeviceID; id != "stage" {
		t.Fatalf("chosen device replaced by %q", id)
	}
}

func TestRecoveryNeedsAMatch(t *testing.T) {
	manager, settings := recoveryManager(t, "", churchDevices())
	manager.listDevices = func(config.Config) ([]Device, error) {
		t.Fatal("devices were listed with no match configured")
		return nil, nil
	}
	if changed, err := manager.RecoverDevice(nil); changed || err != nil {
		t.Fatalf("changed %v, err %v", changed, err)
	}
	if id := settings.Get().Capture.DeviceID; id != "old-desk" {
		t.Fatalf("device replaced by %q", id)
	}
}

func TestRecoveryWaitsForTheRecordingToEnd(t *testing.T) {
	manager, settings := recoveryManager(t, "Mixing desk", churchDevices())
	manager.listDevices = func(config.Config) ([]Device, error) {
		return []Device{{ID: "old-desk", Name: "Mixing desk (USB3.0 Capture)"}}, nil
	}
	active := newControlledCapture()
	manager.startNative = func(config.Config, string, *os.File) (activeCapture, error) { return active, nil }
	if _, err := manager.Start("Recording"); err != nil {
		t.Fatal(err)
	}
	// Stop waits for the recording to be saved, which must finish before the
	// test's temporary folder is removed.
	defer func() { _, _ = manager.Stop() }()
	// The device is renumbered mid-service.
	if changed, err := manager.RecoverDevice(churchDevices()); changed || err != nil {
		t.Fatalf("changed %v, err %v during a recording", changed, err)
	}
	if id := settings.Get().Capture.DeviceID; id != "old-desk" {
		t.Fatalf("device replaced by %q during a recording", id)
	}
}
