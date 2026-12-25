package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"strings"

	"github.com/GeWuYou/mergerail/internal/api/generated"
	"github.com/GeWuYou/mergerail/internal/railclient"
)

func runNotify(ctx context.Context, opts globalOpts, args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: mergerail notify <channels|deliveries> [args...]")
	}
	cli, err := makeClient(opts)
	if err != nil {
		return err
	}
	switch args[0] {
	case "channels":
		return runNotifyChannels(ctx, cli, opts, args[1:], stdout, stderr)
	case "deliveries":
		return runNotifyDeliveries(ctx, cli, opts, args[1:], stdout, stderr)
	default:
		return fmt.Errorf("unknown notify subcommand %q (expected: channels|deliveries)", args[0])
	}
}

func runNotifyChannels(ctx context.Context, cli *railclient.Client, opts globalOpts, args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		args = []string{"list"}
	}
	switch args[0] {
	case "list":
		return runNotifyChannelsList(ctx, cli, opts, args[1:], stdout, stderr)
	case "create":
		return runNotifyChannelsCreate(ctx, cli, opts, args[1:], stdout, stderr)
	case "update":
		return runNotifyChannelsUpdate(ctx, cli, opts, args[1:], stdout, stderr)
	case "delete":
		return runNotifyChannelsDelete(ctx, cli, opts, args[1:], stdout, stderr)
	case "test":
		return runNotifyChannelsTest(ctx, cli, opts, args[1:], stdout, stderr)
	default:
		return fmt.Errorf("unknown notify channels subcommand %q (expected: list|create|update|delete|test)", args[0])
	}
}

func runNotifyChannelsList(ctx context.Context, cli *railclient.Client, opts globalOpts, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("notify channels list", flag.ContinueOnError)
	fs.SetOutput(stderr)
	asJSON := fs.Bool("json", opts.JSONOut, "Output JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	res, err := cli.ListNotificationChannels(ctx)
	if err != nil {
		return err
	}
	if *asJSON {
		return writeJSON(stdout, res)
	}
	if len(res.Channels) == 0 {
		outln(stdout, "No notification channels configured.")
		return nil
	}
	for _, ch := range res.Channels {
		events := make([]string, 0, len(ch.Events))
		for _, ev := range ch.Events {
			events = append(events, string(ev))
		}
		outf(stdout, "%s  %-22s kind=%-15s enabled=%-5v secret=%-5v events=%s repos=%v\n",
			ch.ID, ch.Name, ch.Kind, ch.Enabled, ch.HasSecret, strings.Join(events, ","), ch.RepoPatterns)
	}
	return nil
}

func parseNotifyChannelFlags(
	fsName string,
	opts globalOpts,
	args []string,
	allowIDArg bool,
	stderr io.Writer,
) (string, generated.NotificationChannelRequest, bool, error) {
	fs := flag.NewFlagSet(fsName, flag.ContinueOnError)
	fs.SetOutput(stderr)
	name := fs.String("name", "", "Channel name (required)")
	kind := fs.String("kind", "", "generic_webhook|slack|discord|feishu|dingtalk|telegram|smtp")
	enabled := fs.Bool("enabled", true, "Enable alerts on this channel")
	targetURL := fs.String("target-url", "", "HTTP(S) webhook URL or SMTP host:port")
	secret := fs.String("secret", "", "Write-only secret, bot token, or SMTP password")
	clearSecret := fs.Bool("clear-secret", false, "Clear saved secret on update")
	eventsCSV := fs.String("events", "", "Comma-separated event names (required)")
	reposCSV := fs.String("repos", "", "Comma-separated owner/repo glob patterns (empty matches all)")
	configJSON := fs.String("config", "", "Kind-specific JSON object (e.g. '{\"chat_id\":\"-100123\"}')")
	asJSON := fs.Bool("json", opts.JSONOut, "Output JSON")
	if err := fs.Parse(reorderArgs(fs, args)); err != nil {
		return "", generated.NotificationChannelRequest{}, false, err
	}

	id := ""
	if allowIDArg {
		if fs.NArg() < 1 {
			return "", generated.NotificationChannelRequest{}, false, fmt.Errorf("usage: mergerail notify channels update <channel-id> --name ... --kind ... --events ... [flags]")
		}
		id = strings.TrimSpace(fs.Arg(0))
	}
	if strings.TrimSpace(*name) == "" || strings.TrimSpace(*kind) == "" {
		return "", generated.NotificationChannelRequest{}, false, fmt.Errorf("--name and --kind are required")
	}
	rawEvents := splitCSV(*eventsCSV)
	if len(rawEvents) == 0 {
		return "", generated.NotificationChannelRequest{}, false, fmt.Errorf("--events must specify at least one notification event")
	}
	events := make([]generated.NotificationEventType, 0, len(rawEvents))
	for _, ev := range rawEvents {
		events = append(events, generated.NotificationEventType(ev))
	}

	var cfgPtr *map[string]any
	if strings.TrimSpace(*configJSON) != "" {
		cfg := map[string]any{}
		if err := json.Unmarshal([]byte(*configJSON), &cfg); err != nil {
			return "", generated.NotificationChannelRequest{}, false, fmt.Errorf("--config must be a valid JSON object: %w", err)
		}
		cfgPtr = &cfg
	}

	var patternsPtr *[]string
	if strings.TrimSpace(*reposCSV) != "" {
		pats := splitCSV(*reposCSV)
		patternsPtr = &pats
	} else {
		empty := []string{}
		patternsPtr = &empty
	}

	req := generated.NotificationChannelRequest{
		Name:         strings.TrimSpace(*name),
		Kind:         generated.NotificationChannelKind(strings.TrimSpace(*kind)),
		Enabled:      *enabled,
		Events:       events,
		Config:       cfgPtr,
		RepoPatterns: patternsPtr,
	}
	if strings.TrimSpace(*targetURL) != "" {
		v := strings.TrimSpace(*targetURL)
		req.TargetURL = &v
	}
	if strings.TrimSpace(*secret) != "" {
		v := strings.TrimSpace(*secret)
		req.Secret = &v
	}
	if *clearSecret {
		v := true
		req.ClearSecret = &v
	}
	return id, req, *asJSON, nil
}

func runNotifyChannelsCreate(ctx context.Context, cli *railclient.Client, opts globalOpts, args []string, stdout, stderr io.Writer) error {
	_, req, asJSON, err := parseNotifyChannelFlags("notify channels create", opts, args, false, stderr)
	if err != nil {
		return err
	}
	created, err := cli.CreateNotificationChannel(ctx, req)
	if err != nil {
		return err
	}
	if asJSON {
		return writeJSON(stdout, created)
	}
	outf(stdout, "Created notification channel %s (%s, kind=%s, enabled=%v)\n", created.ID, created.Name, created.Kind, created.Enabled)
	return nil
}

func runNotifyChannelsUpdate(ctx context.Context, cli *railclient.Client, opts globalOpts, args []string, stdout, stderr io.Writer) error {
	id, req, asJSON, err := parseNotifyChannelFlags("notify channels update", opts, args, true, stderr)
	if err != nil {
		return err
	}
	updated, err := cli.UpdateNotificationChannel(ctx, id, req)
	if err != nil {
		return err
	}
	if asJSON {
		return writeJSON(stdout, updated)
	}
	outf(stdout, "Updated notification channel %s (%s, kind=%s, enabled=%v)\n", updated.ID, updated.Name, updated.Kind, updated.Enabled)
	return nil
}

func runNotifyChannelsDelete(ctx context.Context, cli *railclient.Client, opts globalOpts, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("notify channels delete", flag.ContinueOnError)
	fs.SetOutput(stderr)
	asJSON := fs.Bool("json", opts.JSONOut, "Output JSON")
	if err := fs.Parse(reorderArgs(fs, args)); err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return fmt.Errorf("usage: mergerail notify channels delete <channel-id> [--json]")
	}
	res, err := cli.DeleteNotificationChannel(ctx, strings.TrimSpace(fs.Arg(0)))
	if err != nil {
		return err
	}
	return outputAction(stdout, *asJSON, res)
}

func runNotifyChannelsTest(ctx context.Context, cli *railclient.Client, opts globalOpts, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("notify channels test", flag.ContinueOnError)
	fs.SetOutput(stderr)
	asJSON := fs.Bool("json", opts.JSONOut, "Output JSON")
	if err := fs.Parse(reorderArgs(fs, args)); err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return fmt.Errorf("usage: mergerail notify channels test <channel-id> [--json]")
	}
	res, err := cli.TestNotificationChannel(ctx, strings.TrimSpace(fs.Arg(0)))
	if err != nil {
		return err
	}
	if *asJSON {
		return writeJSON(stdout, res)
	}
	if res.Ok {
		outf(stdout, "Delivered test alert to %s (%s) in %dms\n", res.ChannelName, res.ChannelID, res.LatencyMs)
	} else {
		outf(stdout, "Failed test alert to %s (%s) in %dms: %s\n", res.ChannelName, res.ChannelID, res.LatencyMs, strVal(res.Error))
	}
	return nil
}

func runNotifyDeliveries(ctx context.Context, cli *railclient.Client, opts globalOpts, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("notify deliveries", flag.ContinueOnError)
	fs.SetOutput(stderr)
	channelID := fs.String("channel-id", "", "Filter by channel UUIDv7 ID")
	event := fs.String("event", "", "Filter by event name")
	status := fs.String("status", "", "Filter by status (sent|failed|skipped)")
	repo := fs.String("repo", "", "Filter by owner/repo")
	limit := fs.Int("limit", 50, "Maximum rows (1..200)")
	offset := fs.Int("offset", 0, "Offset for pagination")
	asJSON := fs.Bool("json", opts.JSONOut, "Output JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	res, err := cli.ListNotificationDeliveries(ctx, railclient.NotificationDeliveryQuery{
		ChannelID: *channelID,
		Event:     *event,
		Status:    *status,
		Repo:      *repo,
		Limit:     *limit,
		Offset:    *offset,
	})
	if err != nil {
		return err
	}
	if *asJSON {
		return writeJSON(stdout, res)
	}
	if len(res.Deliveries) == 0 {
		outln(stdout, "No notification deliveries recorded.")
		return nil
	}
	outf(stdout, "Notification Deliveries (%d/%d):\n", len(res.Deliveries), res.Total)
	for _, d := range res.Deliveries {
		outf(stdout, "  #%-5d %s  %-18s %-15s event=%-24s status=%-7s http=%d attempts=%d repo=%s %s\n",
			d.ID, d.CreatedAt.UTC().Format("2006-01-02T15:04:05Z"),
			d.ChannelName, d.ChannelKind, d.Event, d.Status, d.HTTPStatus, d.Attempts,
			strVal(d.RepoFullName), strVal(d.ErrorMessage))
	}
	return nil
}
