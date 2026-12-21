package devicepair

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/rvabraham/spot/server/internal/server"
	"github.com/tailscale/tailcat"
	"tailscale.com/types/key"
)

type tunnelFile struct {
	Key    key.NodePrivate      `json:"key"`
	PSK    tailcat.PresharedKey `json:"preshared_key"`
	Relays []uint16             `json:"relays"`
}

type deviceFile struct {
	Key      key.NodePublic `json:"key"`
	Name     string         `json:"name"`
	PairedAt time.Time      `json:"paired_at"`
}

type devicesFile struct {
	Devices []deviceFile `json:"devices"`
}

func serverPairingDir(root, endpoint string) string {
	id := sha256.Sum256([]byte(endpoint))
	return filepath.Join(root, "servers", hex.EncodeToString(id[:]), "pairing")
}

func loadServerPairing(root, dir string) (state State, err error) {
	if err := readPrivate(filepath.Join(root, "pairing", "server.json"), &state); err != nil && !errors.Is(err, os.ErrNotExist) {
		return State{}, errors.New("could not read legacy server pairing state")
	}
	var tunnel tunnelFile
	switch err := readPrivate(filepath.Join(dir, "tunnel.json"), &tunnel); {
	case err == nil:
		if tunnel.Key.IsZero() || tunnel.PSK.IsZero() || len(tunnel.Relays) == 0 {
			return State{}, errors.New("invalid pairing tunnel state")
		}
		for _, id := range tunnel.Relays {
			if id == 0 {
				return State{}, errors.New("invalid pairing tunnel state")
			}
		}
		state.Key, state.PSK, state.RelayIDs = tunnel.Key, tunnel.PSK, tunnel.Relays
	case !errors.Is(err, os.ErrNotExist):
		return State{}, errors.New("could not read pairing tunnel state")
	default:
		if state.RelayID != 0 {
			state.RelayIDs = []uint16{state.RelayID}
		}
	}
	var devices devicesFile
	switch err := readPrivate(filepath.Join(dir, "devices.json"), &devices); {
	case err == nil:
		state.Devices = make([]Device, 0, len(devices.Devices))
		for _, device := range devices.Devices {
			if device.Key.IsZero() {
				return State{}, errors.New("invalid paired device state")
			}
			state.Devices = append(state.Devices, Device{device.Key, server.ServerPairingDevice{
				ID: device.Key.String(), Name: device.Name, PairedAt: device.PairedAt,
			}})
		}
	case !errors.Is(err, os.ErrNotExist):
		return State{}, errors.New("could not read paired device state")
	}
	return state, nil
}

func writePairedDevices(dir string, devices []Device) error {
	record := devicesFile{Devices: make([]deviceFile, 0, len(devices))}
	for _, device := range devices {
		record.Devices = append(record.Devices, deviceFile{device.Key, device.Status.Name, device.Status.PairedAt})
	}
	return writeFormattedPrivate(filepath.Join(dir, "devices.json"), record, true)
}

func readPrivate(path string, state any) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm() != 0600 {
		return errors.New("pairing state must be a regular file with mode 0600")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, state)
}

func writePrivate(path string, state any) error {
	return writeFormattedPrivate(path, state, false)
}

func writeFormattedPrivate(path string, state any, indent bool) error {
	return writePairingState(path, 0600, func(f *os.File) error {
		encoder := json.NewEncoder(f)
		if indent {
			encoder.SetIndent("", "  ")
		}
		return encoder.Encode(state)
	})
}

func writePairingState(path string, mode os.FileMode, write func(*os.File) error) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".pairing-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err = f.Chmod(mode); err == nil {
		err = write(f)
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
