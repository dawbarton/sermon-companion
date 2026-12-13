package capture

import (
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"

	"github.com/dawbarton/sermon-companion/internal/config"
	"github.com/dawbarton/sermon-companion/internal/proc"
)

type Device struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	IsDefault bool   `json:"isDefault"`
}

// ErrDevicesNotEnumerable reports that the configured backend cannot produce a
// list the dock can offer as a dropdown. The FFmpeg backends describe their
// devices as free text meant for a person to read, and inventing structure from
// it would give the operator a list that quietly disagrees with what FFmpeg
// will actually open.
var ErrDevicesNotEnumerable = errors.New("the current capture backend does not provide a selectable device list")

// enumerationMu serialises device enumeration. Each call initialises its own
// miniaudio context, and there is no reason to have two of them interrogating
// the audio subsystem at once.
var enumerationMu sync.Mutex

// DevicePresent reports whether the saved choice would be found by the
// miniaudio backend's own lookup: by identifier when one is saved, otherwise by
// exact name, with an empty or "default" name meaning the system default.
func DevicePresent(devices []Device, id, name string) bool {
	id, name = strings.TrimSpace(id), strings.TrimSpace(name)
	if id == "" && (name == "" || strings.EqualFold(name, "default")) {
		return true
	}
	for index := range devices {
		if id != "" && strings.EqualFold(devices[index].ID, id) {
			return true
		}
		if id == "" && strings.EqualFold(devices[index].Name, name) {
			return true
		}
	}
	return false
}

// MatchDevice finds the one device whose name contains match, ignoring
// capitals. It refuses to choose when several do: two identical capture cards
// differ only by the names given to them in Windows, and guessing between them
// could record the wrong one.
func MatchDevice(devices []Device, match string) (*Device, error) {
	match = strings.ToLower(strings.TrimSpace(match))
	if match == "" {
		return nil, errors.New("capture.deviceMatch is empty")
	}
	var found []*Device
	for index := range devices {
		if strings.Contains(strings.ToLower(devices[index].Name), match) {
			found = append(found, &devices[index])
		}
	}
	switch len(found) {
	case 0:
		return nil, fmt.Errorf("no capture device's name contains %q", match)
	case 1:
		return found[0], nil
	}
	names := make([]string, len(found))
	for index, device := range found {
		names[index] = fmt.Sprintf("%q", device.Name)
	}
	return nil, fmt.Errorf("%d capture devices' names contain %q (%s); make capture.deviceMatch more specific", len(found), match, strings.Join(names, ", "))
}

// Available lists the capture devices the operator can choose between.
func Available(c config.Config) ([]Device, error) {
	if !strings.EqualFold(c.Capture.Backend, "miniaudio") {
		return nil, ErrDevicesNotEnumerable
	}
	enumerationMu.Lock()
	defer enumerationMu.Unlock()
	return listMiniaudioDevices()
}

func PrintDevices(c config.Config, output io.Writer) error {
	if strings.EqualFold(c.Capture.Backend, "miniaudio") {
		devices, err := Available(c)
		if err != nil {
			return err
		}
		fmt.Fprintln(output, "Capture devices:")
		for _, device := range devices {
			defaultText := ""
			if device.IsDefault {
				defaultText = " (default)"
			}
			fmt.Fprintf(output, "  %s%s\n    id: %s\n", device.Name, defaultText, device.ID)
		}
		return nil
	}
	command := proc.Command(c.FFmpeg, DeviceListArgs()...)
	command.Stdout, command.Stderr = output, output
	_ = command.Run() // Device-list commands conventionally return a non-zero status after listing.
	return nil
}
