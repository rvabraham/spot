package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/rvabraham/spot/server/internal/devicepair"
	"github.com/rvabraham/spot/server/internal/devicepolicy"
	"github.com/rvabraham/spot/server/internal/server"
	"github.com/spf13/cobra"
)

func (t *endpoint) newPairCommand() *cobra.Command {
	var name string
	var noWait, asJSON, linkStdin bool
	cmd := &cobra.Command{Use: "pair [LINK]", Short: "Pair a device so it can reach a server magically.", Args: validatePairArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			local := t.pairEndpoint()
			if strings.HasPrefix(local.server, "ssh://") {
				if linkStdin {
					return errors.New("--link-stdin requires a local pairing command")
				}
				return local.pairOverSSH(cmd, "", args, name, noWait, asJSON)
			}
			if linkStdin {
				if len(args) != 0 {
					return errors.New("give the pairing link as an argument or on stdin, not both")
				}
				data, err := io.ReadAll(io.LimitReader(cmd.InOrStdin(), 32<<10))
				if err != nil {
					return err
				}
				return t.joinPairedServer(cmd, strings.TrimSpace(string(data)), name)
			}
			if len(args) == 1 {
				return t.joinPairedServer(cmd, args[0], name)
			}
			return local.pairOpen(cmd, name, noWait, asJSON)
		}}
	cmd.Flags().StringVar(&name, "name", "", "call the server NAME (defaults to the host name)")
	cmd.Flags().BoolVar(&noWait, "no-wait", false, "print the link and exit without waiting for a device")
	cmd.Flags().BoolVar(&asJSON, "json", false, "output the link and the pairing status as JSON, without waiting")
	cmd.Flags().BoolVar(&linkStdin, "link-stdin", false, "read the pairing link from stdin")
	_ = cmd.Flags().MarkHidden("link-stdin")
	for _, spec := range []struct {
		name, use, short string
		args             cobra.PositionalArgs
	}{
		{"list", "list", "List the paired devices", cobra.NoArgs},
		{"remove", "remove DEVICE", "Unpair a device", cobra.ExactArgs(1)},
		{"confirm", "confirm ID|CODE", "Allow the device that is waiting to pair", cobra.RangeArgs(1, 2)},
		{"reject", "reject ID|CODE", "Turn away the device that is waiting to pair", cobra.RangeArgs(1, 2)},
		{"close", "close", "Stop the pairing link from working", cobra.NoArgs},
	} {
		var jsonOutput bool
		child := &cobra.Command{Use: spec.use, Short: spec.short, Args: spec.args, RunE: func(cmd *cobra.Command, args []string) error {
			local := t.pairEndpoint()
			if strings.HasPrefix(local.server, "ssh://") {
				return local.pairOverSSH(cmd, spec.name, args, "", false, jsonOutput)
			}
			return local.pairAction(cmd, spec.name, strings.Join(args, " "), jsonOutput)
		}}
		child.Flags().BoolVar(&jsonOutput, "json", false, "output the pairing status as JSON")
		cmd.AddCommand(child)
	}
	addNetworkUsageErrors(cmd)
	return cmd
}

func validatePairArgs(cmd *cobra.Command, args []string) error {
	if len(args) == 1 && !strings.HasPrefix(args[0], "rex://") {
		return fmt.Errorf("unknown command %q for %q", args[0], cmd.CommandPath())
	}
	return cobra.MaximumNArgs(1)(cmd, args)
}

func (t *endpoint) pairEndpoint() endpoint {
	local := *t
	local.server = t.serverEndpoint()
	if local.server == "" {
		if root, err := serverStateRoot(""); err == nil {
			local.server = "unix://" + filepath.Join(root, "run", "server.sock")
		}
	}
	return local
}

func (t *endpoint) pairInvocation(cmd *cobra.Command) string {
	if !cmd.Flags().Changed("server") && os.Getenv("SPOT_SERVER") == "" {
		if server := os.Getenv("SPOT_PAIR_SSH_SERVER"); strings.HasPrefix(server, "ssh://") {
			remote := endpoint{server: server}
			return remote.networkInvocation()
		}
		return "spot"
	}
	return t.networkInvocation()
}

func (t *endpoint) joinPairedServer(cmd *cobra.Command, link, label string) error {
	if err := devicepolicy.Current().AllowPairing(); err != nil {
		return fmt.Errorf("pairing is turned off by this machine's device policy: %w", err)
	}
	root, err := serverStateRoot("")
	if err != nil {
		return err
	}
	peer, err := devicepair.Join(cmd.Context(), root, link, label, func(name, code string) error {
		_, err := fmt.Fprintf(cmd.OutOrStdout(), "Asking %s to pair with this device.\n\nCode: %s\n\nCheck that %s shows the same code, then allow this device there.\nWaiting for an answer. Press Ctrl-C to stop.\n", name, code, name)
		return err
	})
	if err != nil {
		return pairingJoinError(cmd.OutOrStdout(), err)
	}
	if err := t.syncPairedLabel(cmd, root, peer.Label); err != nil {
		return err
	}
	target := endpoint{server: peer.Label}
	_, err = fmt.Fprintf(cmd.OutOrStdout(), "\nPaired with %s. To reach it, run:\n\n  %s ls\n", peer.Label, target.networkInvocation())
	return err
}

func pairingJoinError(out io.Writer, err error) error {
	var invalid devicepair.InvalidLinkError
	if errors.As(err, &invalid) {
		return withExitStatus(2, err)
	}
	var unanswered *devicepair.UnansweredPairingError
	if errors.As(err, &unanswered) {
		if _, err := fmt.Fprintf(out, "Asking %s to pair with this device.\n", unanswered.Label); err != nil {
			return err
		}
		return withExitStatus(4, errors.New("the server did not answer. The pairing link may have expired or been used already, or the server may be off or unable to reach the network. Ask for a new pairing link on the server and try again"))
	}
	return err
}

func (t *endpoint) pairCall(cmd *cobra.Command, operation string, input any) (json.RawMessage, error) {
	payload, err := json.Marshal(input)
	if err != nil {
		return nil, err
	}
	return t.pairControlCall(cmd.Context(), "server.pairing."+operation, payload)
}

func (t *endpoint) pairControlCall(ctx context.Context, method string, payload json.RawMessage) (json.RawMessage, error) {
	request, cancel := context.WithTimeout(ctx, t.timeout)
	defer cancel()
	client, err := t.openControl(request)
	if err != nil {
		if errors.Is(request.Err(), context.DeadlineExceeded) {
			connection := "connecting to Spot server " + t.serverEndpoint()
			return nil, withExitStatus(4, timeoutError(connection, t.timeout, request.Err()))
		}
		if method == "server.status" && missingServerSocket(err) {
			return nil, t.statusUserUnitError(err)
		}
		return nil, classifyRequestError(err)
	}
	defer client.Close()
	raw, err := client.CallAttached(request, "", method, payload)
	if err != nil && errors.Is(request.Err(), context.DeadlineExceeded) {
		return nil, timeoutError(method, t.timeout, err)
	}
	return raw, classifyRequestError(err)
}

func (t *endpoint) pairOpen(cmd *cobra.Command, name string, noWait, asJSON bool) (err error) {
	raw, err := t.pairCall(cmd, "open", server.ServerPairingOpenInput{Name: name})
	if err != nil {
		return err
	}
	if asJSON {
		return renderAPIJSON(cmd.OutOrStdout(), raw, true)
	}
	var invite server.ServerPairingOpenOutput
	if err := json.Unmarshal(raw, &invite); err != nil {
		return err
	}
	stdin, ok := cmd.InOrStdin().(*os.File)
	if noWait || !ok || !(systemWorldEnv{}).IsTerminal(stdin) {
		cmdPrefix := t.pairInvocation(cmd)
		_, err := fmt.Fprintf(cmd.OutOrStdout(), "Run this on the other device:\n\n  spot pair %s\n\nThe link pairs one device, and works until %s.\nWhen the device asks, see its code with '%s pair list', and answer with '%s pair confirm CODE' or '%s pair reject CODE'.\n", shellQuote(invite.Link), invite.Pairing.OpenUntil.Local().Format("15:04"), cmdPrefix, cmdPrefix, cmdPrefix)
		return err
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(cmd.Context()), t.timeout)
		defer cancel()
		_, _ = t.invokeAPI(ctx, "", "server.pairing.close", nil)
		if errors.Is(err, context.Canceled) {
			err = writePairingInterrupted(cmd.OutOrStdout())
		}
	}()
	qr, err := renderQRCode(invite.Link, colorEnabled(t.color, t.env, cmd.OutOrStdout()))
	if err != nil {
		return err
	}
	if err := writeInteractivePairInvite(cmd.OutOrStdout(), qr, invite); err != nil {
		return err
	}
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	for time.Now().Before(invite.Pairing.OpenUntil) {
		select {
		case <-cmd.Context().Done():
			return cmd.Context().Err()
		case <-ticker.C:
		}
		status, err := t.pairStatus(cmd)
		if err != nil {
			return err
		}
		if status.OpenUntil.IsZero() {
			return nil
		}
		if status.Request.DeviceID == "" {
			continue
		}
		if _, err := fmt.Fprint(cmd.OutOrStdout(), pairingApprovalPrompt(status.Request)); err != nil {
			return err
		}
		input := make(chan string, 1)
		go func() {
			answer, _ := bufio.NewReader(stdin).ReadString('\n')
			input <- strings.TrimSpace(answer)
		}()
		select {
		case <-cmd.Context().Done():
			return cmd.Context().Err()
		case answer := <-input:
			if strings.EqualFold(answer, "y") || strings.EqualFold(answer, "yes") {
				if err := t.pairAction(cmd, "confirm", status.Request.DeviceID, false); err != nil {
					return err
				}
				return writePairingFollowup(cmd.OutOrStdout(), t.pairInvocation(cmd))
			}
			return t.pairAction(cmd, "reject", status.Request.DeviceID, false)
		}
	}
	return nil
}

func writePairingFollowup(out io.Writer, invocation string) error {
	_, err := fmt.Fprintf(out, "See paired devices with '%s pair list', and unpair one with '%s pair remove DEVICE'.\n", invocation, invocation)
	return err
}

func writePairingInterrupted(out io.Writer) error {
	_, _ = fmt.Fprint(out, "\nStopped. The link no longer works.\n")
	return withExitStatus(130, errors.New("interrupted"))
}

func writeInteractivePairInvite(out io.Writer, qr string, invite server.ServerPairingOpenOutput) error {
	_, err := fmt.Fprintf(out, "Scan this code with Spot on the other device:\n\n%s\nOr run this there:\n\n  spot pair %s\n\nThe link pairs one device, and works until %s.\nWaiting for a device to ask. Press Ctrl-C to stop.\n", qr, shellQuote(invite.Link), invite.Pairing.OpenUntil.Local().Format("15:04"))
	return err
}

func pairingApprovalPrompt(request server.ServerPairingRequest) string {
	return fmt.Sprintf("\n%q asks to pair. It shows the code %s.\nAllow it only if your device shows the same code. Allow? [y/N] ", request.Name, request.Code)
}

func (t *endpoint) pairStatus(cmd *cobra.Command) (server.ServerPairingStatus, error) {
	raw, err := t.pairControlCall(cmd.Context(), "server.status", nil)
	var response server.ServerPairingCloseOutput
	if err == nil {
		err = json.Unmarshal(raw, &response)
	}
	if err == nil && response.Pairing.State == "" {
		err = errors.New("this server does not support pairing")
	}
	return response.Pairing, err
}

func (t *endpoint) pairAction(cmd *cobra.Command, action, selector string, asJSON bool) error {
	out := cmd.OutOrStdout()
	if action == "list" {
		status, err := t.pairStatus(cmd)
		if err != nil {
			return err
		}
		if asJSON {
			raw, err := json.Marshal(server.ServerPairingCloseOutput{Pairing: status})
			if err != nil {
				return err
			}
			return renderAPIJSON(out, raw, true)
		}
		if _, err := fmt.Fprintf(out, "pairing: %s\n", status.State); err != nil {
			return err
		}
		if !status.OpenUntil.IsZero() {
			if _, err := fmt.Fprintf(out, "  link works until: %s\n", status.OpenUntil.Local().Format("15:04")); err != nil {
				return err
			}
		}
		if status.Request.DeviceID != "" {
			if _, err := fmt.Fprintf(out, "  waiting: %q with code %s, ID %s\n", status.Request.Name, status.Request.Code, status.Request.DeviceID); err != nil {
				return err
			}
		}
		if len(status.Devices) == 0 {
			_, err = fmt.Fprintf(out, "\nNo devices are paired. Pair one with: %s pair\n", t.pairInvocation(cmd))
			return err
		}
		w := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
		fmt.Fprintln(w, "\nNAME\tID\tPAIRED\tCONNECTED")
		for _, device := range status.Devices {
			connected := "no"
			if device.Connected {
				connected = "yes"
			}
			age := time.Since(device.PairedAt).Truncate(time.Minute)
			paired := "just now"
			if age > 0 {
				paired = strings.TrimSuffix(age.String(), "0s") + " ago"
			}
			fmt.Fprintf(w, "%s\t%.12s\t%s\t%s\n", device.Name, strings.TrimPrefix(device.ID, "nodekey:"), paired, connected)
		}
		return w.Flush()
	}
	var input any = struct{}{}
	var device server.ServerPairingDevice
	if !asJSON && action != "close" {
		status, err := t.pairStatus(cmd)
		if err != nil {
			return err
		}
		device = pairingActionDevice(status, action, selector)
		if device.ID != "" {
			selector = device.ID
		}
	}
	if selector != "" {
		input = map[string]string{"device_id": selector}
	}
	raw, err := t.pairCall(cmd, action, input)
	if err != nil {
		return err
	}
	if asJSON {
		return renderAPIJSON(out, raw, true)
	}
	if device.ID != "" {
		switch action {
		case "confirm":
			_, err = fmt.Fprintf(out, "Paired %q, ID %.12s.\n", device.Name, strings.TrimPrefix(device.ID, "nodekey:"))
		case "reject":
			_, err = fmt.Fprintf(out, "Turned away %q. The link still works for another device.\n", device.Name)
		case "remove":
			_, err = fmt.Fprintf(out, "Unpaired %q, ID %.12s.\n", device.Name, strings.TrimPrefix(device.ID, "nodekey:"))
		}
		return err
	}
	_, err = fmt.Fprintln(out, map[string]string{
		"close": "The pairing link no longer works.", "confirm": "Device paired.", "reject": "Device rejected.", "remove": "Device unpaired.",
	}[action])
	return err
}

func pairingActionDevice(status server.ServerPairingStatus, action, selector string) server.ServerPairingDevice {
	if action != "remove" {
		request := status.Request
		if selector == request.DeviceID || selector != "" && strings.HasPrefix(strings.TrimPrefix(request.DeviceID, "nodekey:"), selector) || strings.ReplaceAll(selector, " ", "") == strings.ReplaceAll(request.Code, " ", "") {
			return server.ServerPairingDevice{ID: request.DeviceID, Name: request.Name}
		}
		return server.ServerPairingDevice{}
	}
	var match server.ServerPairingDevice
	for _, device := range status.Devices {
		if !strings.HasPrefix(device.ID, selector) && !strings.HasPrefix(strings.TrimPrefix(device.ID, "nodekey:"), selector) && device.Name != selector {
			continue
		}
		if match.ID != "" {
			return server.ServerPairingDevice{}
		}
		match = device
	}
	return match
}
