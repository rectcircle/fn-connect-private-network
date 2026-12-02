package command

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/rectcircle/fn-connect-private-network/internal/client"
	cf "github.com/rectcircle/fn-connect-private-network/internal/cloudflare"
	"github.com/rectcircle/fn-connect-private-network/internal/ipc"
	"github.com/rectcircle/fn-connect-private-network/internal/model"
)

type entryCLIResponse = client.EntrySnapshot

func runEntryCommand(ctx context.Context, args []string, env Environment) error {
	invalid := func() error {
		return model.NewError(model.ErrorInvalidArgument, "use link cloudflare-entry status|history|results|refresh|address|set|optimize|apply|mode [auto|performance|saving|manual|dns]; see --help", false)
	}
	if len(args) == 0 {
		return invalid()
	}
	if args[0] == "--help" || args[0] == "-h" {
		_, err := fmt.Fprintln(env.Stdout, entryUsage)
		return err
	}
	action := args[0]
	switch action {
	case "status", "history", "results", "refresh", "address", "set", "optimize", "apply", "mode":
	default:
		return invalid()
	}
	flags := flag.NewFlagSet("link cloudflare-entry "+action, flag.ContinueOnError)
	flags.SetOutput(env.Stderr)
	socket := flags.String("socket", defaultClientSocket(), "client daemon socket")
	asJSON := flags.Bool("json", false, "JSON output; optimize streams NDJSON")
	watch := flags.Bool("watch", false, "watch status and background selection progress until Ctrl-C")
	yes := flags.Bool("yes", false, "accept traffic/reconnection confirmation")
	ip := flags.String("ip", "", "complete IPv4/IPv6 address")
	family := flags.String("family", "", "4 or 6")
	prefix := flags.String("prefix", "", "official Cloudflare CIDR")
	suffix := flags.String("suffix", "", "address suffix within prefix")
	recommended := flags.Bool("recommended", false, "apply daemon-recommended result")
	// Keep positional mode independent of flag placement.
	var options, position []string
	for i := 1; i < len(args); i++ {
		a := args[i]
		if strings.HasPrefix(a, "-") {
			options = append(options, a)
			switch a {
			case "--socket", "--ip", "--family", "--prefix", "--suffix":
				i++
				if i >= len(args) {
					return invalid()
				}
				options = append(options, args[i])
			}
		} else {
			position = append(position, a)
		}
	}
	if err := flags.Parse(options); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return invalid()
	}
	if *watch && action != "status" {
		return invalid()
	}
	if action != "mode" && len(position) != 0 || len(position) > 1 {
		return invalid()
	}
	if *family != "" && *family != "4" && *family != "6" {
		return invalid()
	}
	addressInput := *ip != "" || *prefix != "" || *suffix != ""
	if action != "set" && action != "address" && action != "apply" && addressInput {
		return invalid()
	}
	if (action == "apply" && (*prefix != "" || *suffix != "" || *family != "" || ((*ip != "" && *recommended) || (*ip == "" && !*recommended)))) || (action != "apply" && *recommended) {
		return invalid()
	}
	if action != "set" && action != "address" && action != "refresh" && *family != "" {
		return invalid()
	}
	if action == "set" && !addressInput {
		return invalid()
	}
	if *ip != "" && (*prefix != "" || *suffix != "") {
		return invalid()
	}
	if action == "mode" && len(position) == 1 && position[0] != "auto" && position[0] != "performance" && position[0] != "saving" && position[0] != "manual" && position[0] != "dns" {
		return invalid()
	}
	if err := ensureClientDaemon(ctx, *socket); err != nil {
		return err
	}
	rpc := ipc.Client{SocketPath: *socket, Timeout: 10 * time.Minute}
	output := func(v any) error { return json.NewEncoder(env.Stdout).Encode(v) }
	call := func(method string, in, out any) error { return rpc.Call(ctx, method, in, out) }
	selection := func() (client.EntrySelectionView, error) {
		var v client.EntrySelectionView
		e := call("entry-selection", nil, &v)
		return v, e
	}
	show := func(result entryCLIResponse) error {
		if *asJSON {
			return output(result)
		}
		return printEntryStatus(env.Stdout, result)
	}
	switch action {
	case "mode":
		view, err := selection()
		if err != nil {
			return err
		}
		if len(position) == 1 {
			if err = call("entry-selection", map[string]string{"fnId": view.FNID, "mode": position[0]}, &view); err != nil {
				return err
			}
		}
		if *asJSON {
			return output(view)
		}
		_, err = fmt.Fprintf(env.Stdout, "Mode: %s\nNetwork: %s\n%s\n", view.Mode, view.NetworkLabel, view.Description)
		return err
	case "address", "set":
		var editor cf.AddressEditor
		draft := cf.AddressDraft{Family: *family, Prefix: *prefix, Suffix: *suffix, IP: *ip}
		if err := call("cloudflare-address", draft, &editor); err != nil {
			return err
		}
		if editor.Error != "" {
			return model.NewError(model.ErrorInvalidArgument, editor.Error, false)
		}
		if action == "address" {
			if *asJSON {
				return output(editor)
			}
			_, err := fmt.Fprintf(env.Stdout, "IPv%s\nPrefixes:\n%s\nIP: %s\n", editor.Family, strings.Join(editor.Prefixes, "\n"), editor.IP)
			return err
		}
		view, err := selection()
		if err != nil {
			return err
		}
		var preview client.EntryEditPreview
		if err = call("prepare-cloudflare-entry", client.EntryEditRequest{FNID: view.FNID, Address: draft}, &preview); err != nil {
			return err
		}
		if preview.Editor.Error != "" || preview.Settings.IP == "" {
			return model.NewError(model.ErrorInvalidArgument, "invalid or incomplete entry address: "+preview.Editor.Error, false)
		}
		if !preview.Changed {
			if *asJSON {
				return output(preview)
			}
			_, err = fmt.Fprintln(env.Stdout, "Entry unchanged.")
			return err
		}
		if preview.Confirm {
			ok, e := confirmEntry(ctx, env, *asJSON, *yes, "Changing the entry reconnects Cloudflare and may interrupt current access.")
			if e != nil || !ok {
				return e
			}
		}
		var result entryCLIResponse
		if err = call("set-cloudflare-entry", client.CloudflareEntryRequest{FNID: view.FNID, ManualAddress: true, Settings: preview.Settings, ExpectedSettings: &preview.Previous}, &result); err != nil {
			return err
		}
		return show(result)
	case "optimize":
		var preview client.MeasurementPreview
		if err := call("measurement-preview", client.MeasurementPreviewRequest{Kind: "entry"}, &preview); err != nil {
			return err
		}
		ok, err := confirmEntry(ctx, env, *asJSON, *yes, strings.Join(append([]string{preview.Title}, preview.Messages...), "\n"))
		if err != nil || !ok {
			return err
		}
		var result entryCLIResponse
		progress := entryCLIProgress{out: env.Stdout, printed: map[string]bool{}}
		err = rpc.Stream(ctx, preview.Action, nil, func(raw json.RawMessage) (bool, error) {
			if err := json.Unmarshal(raw, &result); err != nil {
				return false, err
			}
			if *asJSON {
				if err := output(result); err != nil {
					return false, err
				}
			} else if err := progress.update(result); err != nil {
				return false, err
			}
			return result.Stage == "completed" || result.Stage == "failed" || result.Stage == "canceled", nil
		})
		if !*asJSON {
			if e := progress.clear(); err == nil {
				err = e
			}
		}
		if err != nil {
			return err
		}
		if result.Error != "" || result.Stage == "failed" {
			return model.NewError(model.ErrorUnavailable, result.Error, false)
		}
		if !*asJSON {
			for _, row := range result.View.Rows {
				if row.Recommended {
					if _, err = fmt.Fprintln(env.Stdout, "Recommended entry:", row.IP); err != nil {
						return err
					}
					break
				}
			}
			if preview.Review {
				_, err = fmt.Fprintln(env.Stdout, "Preferences unchanged. Apply a result with: fncpn link cloudflare-entry apply --ip <IP> (or --recommended).")
			} else {
				_, err = fmt.Fprintln(env.Stdout, result.Message)
			}
		}
		return err
	case "apply", "results":
		var report entryCLIResponse
		if err := call("cloudflare-entry-report", nil, &report); err != nil {
			return err
		}
		if action == "results" {
			if *asJSON {
				return output(report)
			}
			return printEntryRows(env.Stdout, report.View.Rows)
		}
		chosen := *ip
		if *recommended {
			for _, row := range report.View.Rows {
				if row.Recommended {
					chosen = row.IP
					break
				}
			}
			if chosen == "" {
				return model.NewError(model.ErrorUnavailable, "no applicable recommendation; run entry optimize", false)
			}
		}
		var preview client.EntryApplicationPreview
		if err := call("prepare-entry-application", client.EntryApplicationSelection{FNID: report.FNID, IP: chosen, TestedAt: report.TestedAt}, &preview); err != nil {
			return err
		}
		if !preview.Changed {
			if *asJSON {
				return output(preview)
			}
			_, err := fmt.Fprintln(env.Stdout, preview.Title)
			return err
		}
		if preview.Confirm {
			ok, err := confirmEntry(ctx, env, *asJSON, *yes, preview.Title+"\n"+preview.Message)
			if err != nil || !ok {
				return err
			}
		}
		var result entryCLIResponse
		if err := call("set-cloudflare-entry", preview.Request, &result); err != nil {
			return err
		}
		return show(result)
	default:
		if action == "status" && *watch {
			ticker := time.NewTicker(time.Second)
			defer ticker.Stop()
			var previous string
			for {
				var result entryCLIResponse
				if err := call("cloudflare-entry", nil, &result); err != nil {
					return err
				}
				raw, err := json.Marshal(result)
				if err != nil {
					return err
				}
				if string(raw) != previous {
					if err := show(result); err != nil {
						return err
					}
					previous = string(raw)
				}
				select {
				case <-ctx.Done():
					return nil
				case <-ticker.C:
				}
			}
		}
		method := "cloudflare-entry"
		var in any
		if action == "refresh" {
			method = "cloudflare-entry-candidates"
			in = map[string]string{"ipVersion": *family}
		}
		var result entryCLIResponse
		if err := call(method, in, &result); err != nil {
			return err
		}
		if *asJSON {
			return output(result)
		}
		if action == "history" {
			for _, row := range result.Controls.History {
				if _, err := fmt.Fprintf(env.Stdout, "%s | %s | %s | %s\n", row.At, row.Outcome, row.Reason, row.Transition); err != nil {
					return err
				}
				if row.Metrics != nil {
					if err := printEntryRows(env.Stdout, []cf.MeasurementRow{*row.Metrics}); err != nil {
						return err
					}
				}
				if row.Detail != "" {
					if _, err := fmt.Fprintln(env.Stdout, row.Detail); err != nil {
						return err
					}
				}
			}
			return nil
		}
		return printEntryStatus(env.Stdout, result)
	}
}

func confirmEntry(ctx context.Context, env Environment, asJSON, yes bool, message string) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if yes {
		return true, nil
	}
	if asJSON {
		return false, model.NewError(model.ErrorInvalidArgument, "confirmation required; pass --yes", false)
	}
	if _, err := fmt.Fprintln(env.Stderr, message+"\nContinue? [y/N]:"); err != nil {
		return false, err
	}
	if env.Stdin == nil {
		return false, nil
	}
	type response struct {
		text string
		err  error
	}
	answers := make(chan response, 1)
	go func() { text, err := bufio.NewReader(env.Stdin).ReadString('\n'); answers <- response{text, err} }()
	select {
	case <-ctx.Done():
		return false, ctx.Err()
	case answer := <-answers:
		if answer.err != nil && answer.err != io.EOF {
			return false, answer.err
		}
		text := strings.TrimSpace(answer.text)
		return strings.EqualFold(text, "y") || strings.EqualFold(text, "yes"), ctx.Err()
	}
}
func printEntryRows(out io.Writer, rows []cf.MeasurementRow) error {
	for _, row := range rows {
		mark := ""
		if row.Recommended {
			mark += " [recommended]"
		}
		if row.Current {
			mark += " [current]"
		}
		if _, err := fmt.Fprintf(out, "IPv%s %s %s%s | download %s | upload %s | %s\n", row.Family, row.IP, row.Location, mark, speedTestMetric(row.Download, "Mbps", false), speedTestMetric(row.Upload, "Mbps", false), row.Status); err != nil {
			return err
		}
		if row.Detail != "" {
			if _, err := fmt.Fprintln(out, row.Detail); err != nil {
				return err
			}
		}
	}
	return nil
}
func printEntryStatus(out io.Writer, s entryCLIResponse) error {
	if _, err := fmt.Fprintf(out, "NAS: %s\nMode: %s | Network: %s\nSelected entry: IPv%s %s\nActual entry: %s\n%s\n", s.FNID, s.Controls.Selection.Mode, s.Controls.Selection.NetworkLabel, s.Controls.Editor.Family, s.Controls.Editor.IP, s.ActualIP, s.Controls.Status); err != nil {
		return err
	}
	if s.Controls.Editor.Pending {
		if _, err := fmt.Fprintln(out, "Entry: pending selection"); err != nil {
			return err
		}
	}
	if s.Controls.Progress != nil {
		if _, err := fmt.Fprintln(out, s.Controls.Progress.Summary); err != nil {
			return err
		}
		if err := printEntryRows(out, s.Controls.Progress.Rows); err != nil {
			return err
		}
	}
	if s.Controls.Current != nil {
		if err := printEntryRows(out, []cf.MeasurementRow{*s.Controls.Current}); err != nil {
			return err
		}
	}
	if len(s.Candidates) > 0 {
		_, err := fmt.Fprintln(out, "Candidates:", strings.Join(s.Candidates, ", "))
		return err
	}
	return nil
}

type entryCLIProgress struct {
	out            io.Writer
	width          int
	printed        map[string]bool
	screenFinished bool
}

func (p *entryCLIProgress) clear() error {
	if p.width == 0 {
		return nil
	}
	_, err := fmt.Fprintf(p.out, "\r%s\r", strings.Repeat(" ", p.width))
	p.width = 0
	return err
}
func (p *entryCLIProgress) update(s entryCLIResponse) error {
	if s.Stage == "screening" {
		return p.live(fmt.Sprintf("Screening | checked %d/%d | available %d", s.ScreenChecked, s.ScreenTotal, s.ScreenAvailable))
	}
	if !p.screenFinished && s.ScreenTotal > 0 {
		if err := p.clear(); err != nil {
			return err
		}
		status := "Screening incomplete"
		if s.ScreenChecked == s.ScreenTotal {
			status = "Screening complete"
		}
		if _, err := fmt.Fprintf(p.out, "%s | checked %d/%d | available %d | selected %d\n",
			status, s.ScreenChecked, s.ScreenTotal, s.ScreenAvailable, s.Total); err != nil {
			return err
		}
		p.screenFinished = true
	}
	for _, row := range s.View.Rows {
		if row.State == "running" || row.State == "pending" || p.printed[row.ID] {
			continue
		}
		if err := p.clear(); err != nil {
			return err
		}
		if err := printEntryRows(p.out, []cf.MeasurementRow{row}); err != nil {
			return err
		}
		p.printed[row.ID] = true
	}
	if s.Stage != "testing" || s.CurrentIP == "" || p.printed[s.CurrentIP] {
		return p.clear()
	}
	rate := fmt.Sprintf("%.2f Mbps %.1f s", s.Mbps, float64(s.ElapsedMS)/1000)
	line := fmt.Sprintf("Testing %d/%d | %s", s.Candidate, s.Total, s.CurrentIP)
	var download *float64
	for _, row := range s.View.Rows {
		if row.IP == s.CurrentIP {
			if row.Location != "" {
				line += " " + row.Location
			}
			download = row.Download
			break
		}
	}
	if s.Direction == "upload" {
		return p.live(fmt.Sprintf("%s | download %s | upload %s", line, speedTestMetric(download, "Mbps", false), rate))
	}
	return p.live(fmt.Sprintf("%s | download %s", line, rate))
}

func (p *entryCLIProgress) live(line string) error {
	padding := max(0, p.width-len(line))
	_, err := fmt.Fprintf(p.out, "\r%s%s", line, strings.Repeat(" ", padding))
	p.width = len(line)
	return err
}

const entryUsage = `Choose the Cloudflare entry IP this device uses to reach the current NAS.
This setting applies only to Cloudflare tunnel connections.
The client can select the entry automatically, or you can specify it manually.

Commands:
  fncpn link cloudflare-entry status [--watch] [--json]
  fncpn link cloudflare-entry history|results [--json]
  fncpn link cloudflare-entry mode [auto|performance|saving|manual|dns] [--json]
  fncpn link cloudflare-entry address [--family 4|6] [--prefix CIDR --suffix SUFFIX | --ip IP] [--json]
  fncpn link cloudflare-entry set --ip IP [--yes] [--json]
  fncpn link cloudflare-entry set --family 4|6 --prefix CIDR --suffix SUFFIX [--yes] [--json]
  fncpn link cloudflare-entry refresh [--family 4|6] [--json]
  fncpn link cloudflare-entry optimize [--yes] [--json]
  fncpn link cloudflare-entry apply (--ip IP | --recommended) [--yes] [--json]
All commands accept --socket PATH. JSON optimize emits NDJSON. Ctrl-C cancels.
Manual optimization retains preferences until apply; smart optimization applies in the daemon.
--yes accepts extra traffic/reconnection. Required for JSON operations that need confirmation.`
