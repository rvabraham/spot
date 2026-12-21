package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"runtime"
	"strings"
	"time"

	control "github.com/rvabraham/spot/server/internal/server/http"
	"github.com/spf13/cobra"
)

const audioFlavorPrefix = "com.superlogical.audio."

func (t *endpoint) newAudioCommand(flavor string) *cobra.Command {
	root := &cobra.Command{Use: flavor, RunE: func(cmd *cobra.Command, _ []string) error { return cmd.Help() }}
	var statusSession, streamSession string
	var wait bool
	var duration time.Duration
	status := &cobra.Command{Use: "status", Short: "Show whether the device is ready", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return t.audio(cmd, statusSession, flavor, nil) }}
	status.Flags().StringVarP(&statusSession, "session", "s", "", "use session SESSION")
	root.AddCommand(status)
	action := "record"
	if flavor == "microphone" {
		action = "send"
		access := &cobra.Command{Use: "access", Short: "Ask for permission to use the microphone", Args: cobra.NoArgs,
			RunE: func(cmd *cobra.Command, _ []string) error {
				_, err := fmt.Fprintln(cmd.OutOrStdout(), "unsupported")
				return err
			}}
		install := &cobra.Command{Use: "install", Short: "Install the microphone driver on this Mac", Args: cobra.NoArgs,
			RunE: func(_ *cobra.Command, _ []string) error {
				if runtime.GOOS != "darwin" {
					return errors.New("only macOS needs the Spot Microphone driver")
				}
				return errors.New("the Spot Microphone driver is unavailable")
			}}
		install.Flags().String("from", "", "install the driver bundle at PATH")
		root.AddCommand(access, install)
	}
	stream := &cobra.Command{Use: action + " FILE", Args: func(cmd *cobra.Command, args []string) error {
		if err := cobra.ExactArgs(1)(cmd, args); err != nil {
			return commandUsageError(cmd, err)
		}
		return nil
	}, RunE: func(cmd *cobra.Command, args []string) error {
		opts := &audioStreamOptions{path: args[0], wait: wait, duration: duration}
		if flavor == "microphone" {
			opts.input = cmd.InOrStdin()
			if args[0] != "-" {
				input, closeInput, err := openMicrophoneWAV(args[0])
				if err != nil {
					return commandUsageError(cmd, err)
				}
				defer closeInput()
				opts.input = input
			}
		}
		return t.audio(cmd, streamSession, flavor, opts)
	}}
	stream.Flags().StringVarP(&streamSession, "session", "s", "", "use session SESSION")
	if flavor == "microphone" {
		stream.Short = "Play a WAV file, or raw PCM from stdin with -, into Spot Microphone"
		stream.Flags().BoolVar(&wait, "wait", false, "wait until a program records from the microphone before playing")
	} else {
		stream.Short = "Save what plays on Spot Speaker to a WAV file"
		stream.Flags().DurationVar(&duration, "duration", 10*time.Second, "record for DURATION")
	}
	root.AddCommand(stream)
	return root
}

func (t *endpoint) audio(cmd *cobra.Command, selector, flavor string, opts *audioStreamOptions) error {
	if selector == "" {
		selector = os.Getenv("SPOT_SESSION")
	}
	ids, err := t.listSessionIDs(cmd, selector, false)
	if err != nil {
		var count *listSessionCountError
		if errors.As(err, &count) && count.count == 0 {
			if selector == "" {
				err = errors.New("session target default not found: no sessions")
			} else {
				err = fmt.Errorf("session target %q not found", selector)
			}
			cmd.PrintErrf("Error: %v\n", err)
			return withExitStatus(3, err)
		}
		return err
	}
	ctx := cmd.Context()
	dialCtx, cancel := context.WithTimeout(ctx, t.timeout)
	client, err := t.openControl(dialCtx, control.PreviewRevision)
	if err != nil {
		defer cancel()
		return t.connectTimeoutError(dialCtx, err)
	}
	cancel()
	defer client.Close()
	sessionID := ids[0]
	call := func(method string, fields map[string]any) (json.RawMessage, error) {
		if fields == nil {
			fields = map[string]any{}
		}
		fields["session_id"] = sessionID
		raw, err := json.Marshal(fields)
		if err != nil {
			return nil, err
		}
		callCtx, cancel := context.WithTimeout(ctx, t.timeout)
		defer cancel()
		return client.Call(callCtx, method, raw)
	}
	if _, err := call("session.attach", nil); err != nil {
		return err
	}
	raw, err := call("session.list_blocks", nil)
	if err != nil {
		return err
	}
	var listed struct {
		Blocks []struct {
			ID     string `json:"block_id"`
			Flavor string `json:"flavor"`
		} `json:"blocks"`
	}
	if err := json.Unmarshal(raw, &listed); err != nil {
		return err
	}
	var id string
	for _, block := range listed.Blocks {
		if block.Flavor == audioFlavorPrefix+flavor {
			id = block.ID
			break
		}
	}
	device := "Spot " + strings.ToUpper(flavor[:1]) + flavor[1:]
	action := "record"
	if flavor == "microphone" {
		action = "send"
	}
	if id == "" {
		if opts == nil {
			_, err := fmt.Fprintf(cmd.OutOrStdout(), "No %s in this session yet. spot %s %s, or the %s in Spot on another device, adds one.\n", flavor, flavor, action, flavor)
			return err
		}
		raw, err := call("session.new_block", map[string]any{"flavor": audioFlavorPrefix + flavor, "label": flavor})
		if err != nil {
			return err
		}
		var created struct {
			ID string `json:"block_id"`
		}
		if err := json.Unmarshal(raw, &created); err != nil {
			return err
		}
		id = created.ID
	}
	if opts != nil {
		if _, err := call("session.own_block", map[string]any{"block_ids": []string{id}, "mode": "take"}); err != nil {
			return err
		}
	}
	readStatus := func() (audioDeviceStatus, error) {
		raw, err := call(audioFlavorPrefix+"status", map[string]any{"block_id": id, "args": struct{}{}})
		var status audioDeviceStatus
		if err != nil {
			return status, err
		}
		err = json.Unmarshal(raw, &status)
		return status, err
	}
	status, err := readStatus()
	if err != nil {
		return err
	}
	if opts == nil || !status.Ready {
		if err := status.render(cmd.OutOrStdout(), flavor); err != nil {
			return err
		}
		if opts != nil {
			return fmt.Errorf("%s isn't ready", device)
		}
		return nil
	}
	protocol := control.SpeakerProtocol
	if flavor == "microphone" {
		protocol = control.MicrophoneProtocol
	}
	raw, err = call("data.connect", map[string]any{"block_id": id, "data_ref_id": "audio", "subprotocol": protocol})
	if err != nil {
		return err
	}
	var ticket struct {
		Ticket string `json:"ticket"`
	}
	if err := json.Unmarshal(raw, &ticket); err != nil {
		return err
	}
	streamCtx := ctx
	if flavor == "speaker" {
		if opts.duration < 0 {
			return errors.New("recording duration cannot be negative")
		}
		var stop context.CancelFunc
		streamCtx, stop = context.WithTimeout(ctx, opts.duration+2*t.timeout)
		defer stop()
	}
	stream, err := t.openAudioStream(streamCtx, protocol, ticket.Ticket)
	if err != nil {
		return err
	}
	defer stream.Close()
	if flavor == "speaker" {
		return recordSpeaker(cmd, stream, opts)
	}
	if opts.wait && !status.Listening {
		cmd.PrintErrln("waiting for a program to record from Spot Microphone…")
		for !status.Listening {
			if err := waitAudioTick(ctx, 100*time.Millisecond); err != nil {
				return err
			}
			status, err = readStatus()
			if err != nil {
				return err
			}
		}
	}
	return sendMicrophone(cmd, stream, opts.input)
}

type audioDeviceStatus struct {
	Backend   string `json:"backend"`
	Ready     bool   `json:"ready"`
	Listening bool   `json:"listening"`
	Playing   bool   `json:"playing"`
	Source    *struct {
		ClientID  string `json:"client_id"`
		Streaming bool   `json:"streaming"`
	} `json:"source"`
	Problems []struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"problems"`
}

func (s audioDeviceStatus) render(w io.Writer, flavor string) error {
	yesNo := func(value bool) string {
		if value {
			return "yes"
		}
		return "no"
	}
	var text strings.Builder
	fmt.Fprintf(&text, "%-11s%s\n%-11s%s\n", "backend", s.Backend, "ready", yesNo(s.Ready))
	if flavor == "microphone" {
		fmt.Fprintf(&text, "%-11s%s\n", "listening", yesNo(s.Listening))
	} else {
		fmt.Fprintf(&text, "%-11s%s\n", "playing", yesNo(s.Playing))
	}
	source := "none"
	if s.Source != nil {
		source = fmt.Sprintf("%s (streaming: %s)", s.Source.ClientID, yesNo(s.Source.Streaming))
	}
	fmt.Fprintf(&text, "%-11s%s\n", "source", source)
	for _, p := range s.Problems {
		fmt.Fprintf(&text, "%-11s%s\n%11s%s\n", "problem", p.Code, "", p.Message)
	}
	_, err := io.WriteString(w, text.String())
	return err
}
