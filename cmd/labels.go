// Copyright 2026 Yigit Yargili
// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"time"

	"crantcli/internal/labelhost"
	"crantcli/internal/nglstate"
	"crantcli/internal/segprops"

	"github.com/spf13/cobra"
)

// labelsClean deletes tracked label sources. Tests replace it so they never
// touch a real gist or hook.
var labelsClean = labelhost.Clean

var labelsCmd = &cobra.Command{
	Use:   "labels",
	Short: "Manage label sources created by commands using --labels",
	Long: `Manage label sources (gists or hook-published) that 'add --labels' and
'cave-history --labels' created and tracked.

With --clean, deletes tracked sources older than --older-than. Use --all to delete
every tracked source regardless of age. Hook-published sources are cleaned via
the same --labels-hook command used to create them. --all, --older-than and
--labels-hook apply only with --clean.

Note: deleting a source removes its labels from any saved/shared state that still
references it.`,
	Args: cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		clean, err := cmd.Flags().GetBool("clean")
		if err != nil {
			return err
		}
		if !clean {
			if err := rejectCleanFlagsWithoutClean(cmd); err != nil {
				return err
			}
			return cmd.Help()
		}
		return runLabelsClean(cmd)
	},
}

func init() {
	labelsCmd.Flags().Bool("clean", false, "Delete label sources tracked by crantcli")
	registerCleanFlags(labelsCmd)

	cleanCmd := &cobra.Command{
		Use:        "clean",
		Short:      "Delete label sources (gists or hook-published) tracked by crantcli",
		Args:       cobra.NoArgs,
		Hidden:     true,
		Deprecated: "use 'labels --clean' instead; the clean subcommand will be removed in v0.25.0",
		RunE: func(cmd *cobra.Command, args []string) error {
			return runLabelsClean(cmd)
		},
	}
	registerCleanFlags(cleanCmd)

	labelsCmd.AddCommand(cleanCmd)
	rootCmd.AddCommand(labelsCmd)
}

// Clean-only flags: registerCleanFlags declares them and
// rejectCleanFlagsWithoutClean reports them, so the two lists cannot drift.
const (
	cleanFlagAll        = "all"
	cleanFlagOlderThan  = "older-than"
	cleanFlagLabelsHook = "labels-hook"
)

// cleanFlagNames lists the clean-only flags in the order the rejection message
// names them.
var cleanFlagNames = []string{cleanFlagAll, cleanFlagOlderThan, cleanFlagLabelsHook}

// registerCleanFlags declares the flags shared by 'labels --clean' and the
// deprecated 'labels clean' subcommand, keeping their names and help identical.
func registerCleanFlags(cmd *cobra.Command) {
	cmd.Flags().Bool(cleanFlagAll, false, "Delete every tracked label source regardless of age")
	cmd.Flags().Duration(cleanFlagOlderThan, 168*time.Hour, "Delete tracked sources older than this (ignored with --all)")
	cmd.Flags().String(cleanFlagLabelsHook, "", "Hook command used to clean hook-published sources; defaults to $CRANT_LABELS_HOOK")
	mustRegisterFlagCompletion(cmd, cleanFlagOlderThan, noFileCompletion)
	mustRegisterFlagCompletion(cmd, cleanFlagLabelsHook, noFileCompletion)
}

// runLabelsClean deletes tracked label sources and reports how many remain.
func runLabelsClean(cmd *cobra.Command) error {
	all, err := cmd.Flags().GetBool("all")
	if err != nil {
		return err
	}
	olderThan, err := cmd.Flags().GetDuration("older-than")
	if err != nil {
		return err
	}
	if !all && olderThan < 0 {
		return fmt.Errorf("--older-than must be non-negative")
	}
	hook, err := cmd.Flags().GetString("labels-hook")
	if err != nil {
		return err
	}

	deleted, kept, err := labelsClean(all, olderThan, resolveLabelsHook(hook))
	if err != nil {
		return err
	}
	fmt.Fprintf(cmd.ErrOrStderr(), "Deleted %d label source(s); %d still tracked\n", deleted, kept)
	return nil
}

// rejectCleanFlagsWithoutClean names clean-only flags passed without --clean,
// which would otherwise be dropped while the bare command prints its help.
func rejectCleanFlagsWithoutClean(cmd *cobra.Command) error {
	var set []string
	for _, name := range cleanFlagNames {
		if cmd.Flags().Changed(name) {
			set = append(set, "--"+name)
		}
	}
	if len(set) == 0 {
		return nil
	}
	return fmt.Errorf("%s can only be used with --clean", strings.Join(set, " and "))
}

func resolveLabelsHook(flagValue string) string {
	if flagValue != "" {
		return flagValue
	}
	return os.Getenv("CRANT_LABELS_HOOK")
}

// noLabelTags is the --label-tags value that publishes labels without any
// filterable tag chips.
const noLabelTags = "none"

// labelFieldList renders the fields --label-by and --label-tags accept.
var labelFieldList = strings.Join(segprops.Fields, ", ")

// defaultLabelBy and defaultLabelTags render the built-in label configuration as
// flag values, so --help states what an omitted flag does and every run parses
// the same shape of input.
var (
	defaultLabelBy   = strings.Join(defaultLabelFields(), ",")
	defaultLabelTags = strings.Join(segprops.DefaultOptions().TagFields, ",")
)

// defaultLabelFields is the built-in label field followed by its fallbacks, in
// the order --label-by takes them.
func defaultLabelFields() []string {
	opts := segprops.DefaultOptions()
	return append([]string{opts.LabelField}, opts.LabelFallbacks...)
}

// registerLabelFlags declares the flags shared by every command that publishes
// labels, keeping their names, defaults, and help text identical.
func registerLabelFlags(cmd *cobra.Command, enabled *bool, ttl *time.Duration, hook, by, tags *string) {
	cmd.Flags().BoolVar(enabled, "labels", false, "Attach CRANT metadata labels (via an ephemeral secret GitHub gist) so the --label-by field shows next to root IDs in the Seg. panel; requires the gh CLI, or a publish hook via --labels-hook/$CRANT_LABELS_HOOK")
	cmd.Flags().DurationVar(ttl, "labels-ttl", 168*time.Hour, "Delete previously-created label sources older than this on each --labels run")
	cmd.Flags().StringVar(hook, "labels-hook", "", "Command to publish/clean label sources instead of a GitHub gist (receives info JSON on stdin, prints {\"url\",\"id\"}); defaults to $CRANT_LABELS_HOOK")
	cmd.Flags().StringVar(by, "label-by", defaultLabelBy, "Field shown as the --labels label: "+labelFieldList+". Further comma-separated fields are fallbacks, each tried when the previous one is empty")
	cmd.Flags().StringVar(tags, "label-tags", defaultLabelTags, "Comma-separated fields published as filterable tag chips ("+labelFieldList+"), or '"+noLabelTags+"' for no tags")

	mustRegisterFlagCompletion(cmd, "labels-ttl", noFileCompletion)
	mustRegisterFlagCompletion(cmd, "labels-hook", noFileCompletion)
	mustRegisterFlagCompletion(cmd, "label-by", completeLabelFields(nil))
	mustRegisterFlagCompletion(cmd, "label-tags", completeLabelFields([]string{noLabelTags}))
}

// resolveLabelOptions turns --label-by and --label-tags into the segment
// properties configuration. --label-by names the label field first and its
// fallbacks after it; --label-tags names the filterable tag fields, or
// "none"/empty for a label-only source.
func resolveLabelOptions(labelBy, labelTags string) (segprops.Options, error) {
	labelFields, err := parseLabelFields("label-by", labelBy)
	if err != nil {
		return segprops.Options{}, err
	}
	if len(labelFields) == 0 {
		return segprops.Options{}, fmt.Errorf("invalid --label-by %q: name at least one field; valid fields: %s", labelBy, labelFieldList)
	}

	opts := segprops.Options{LabelField: labelFields[0], LabelFallbacks: labelFields[1:]}
	if strings.TrimSpace(labelTags) == noLabelTags {
		return opts, nil
	}
	tagFields, err := parseLabelFields("label-tags", labelTags)
	if err != nil {
		return segprops.Options{}, err
	}
	opts.TagFields = tagFields
	return opts, nil
}

// parseLabelFields splits a comma-separated field list, rejecting unknown and
// repeated fields. A repeat would name the same value twice, which reads as a
// mistake rather than a request.
func parseLabelFields(flagName, value string) ([]string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil, nil
	}

	parts := strings.Split(value, ",")
	fields := make([]string, 0, len(parts))
	for _, part := range parts {
		field := strings.TrimSpace(part)
		if field == "" {
			return nil, fmt.Errorf("invalid --%s %q: empty field", flagName, value)
		}
		if !segprops.ValidField(field) {
			return nil, fmt.Errorf("invalid --%s %q; valid fields: %s", flagName, field, labelFieldList)
		}
		if slices.Contains(fields, field) {
			return nil, fmt.Errorf("invalid --%s %q: %q is repeated", flagName, value, field)
		}
		fields = append(fields, field)
	}
	return fields, nil
}

// warnUnshapedLabelFlags names label-shaping flags set on a run that publishes
// nothing, since they would otherwise be dropped without a word.
func warnUnshapedLabelFlags(w io.Writer, cmd *cobra.Command, labels bool) {
	if labels || cmd == nil {
		return
	}

	var set []string
	for _, name := range []string{"label-by", "label-tags"} {
		if cmd.Flags().Changed(name) {
			set = append(set, "--"+name)
		}
	}
	if len(set) == 0 {
		return
	}

	verb := "have"
	if len(set) == 1 {
		verb = "has"
	}
	fmt.Fprintf(w, "Warning: %s %s no effect without --labels\n", strings.Join(set, " and "), verb)
}

// labelFieldName names the field a published source labels by, mirroring the
// default segprops applies when the field is unset.
func labelFieldName(opts segprops.Options) string {
	if opts.LabelField == "" {
		return segprops.DefaultOptions().LabelField
	}
	return opts.LabelField
}

// attachSegmentPropertyLabels publishes one source shared by all supplied layers.
func attachSegmentPropertyLabels(errOut io.Writer, layers []map[string]interface{}, info []byte, labelName string, ttl time.Duration, hookCmd string) error {
	prior, err := prepareLabelPublishing(errOut, ttl, hookCmd)
	if err != nil {
		return err
	}
	pub, err := publishTrackedLabelSource(errOut, info, hookCmd)
	if err != nil {
		return err
	}

	for _, layer := range layers {
		if err := nglstate.EnsureSegmentPropertiesSource(layer, pub.URL, prior); err != nil {
			return fmt.Errorf("attaching label source: %w", err)
		}
	}
	fmt.Fprintf(errOut, "Attached %s labels (%s %s)\n", labelName, pub.Kind, pub.ID)
	return nil
}

// prepareLabelPublishing checks the publisher and cleans expired sources,
// retaining their URLs so layers can replace them even after cleanup. The URLs
// an earlier cleanup deleted are returned too, since saved states still carry
// them.
func prepareLabelPublishing(errOut io.Writer, ttl time.Duration, hookCmd string) ([]string, error) {
	if ttl < 0 {
		return nil, fmt.Errorf("--labels-ttl must be non-negative")
	}
	if hookCmd == "" {
		// Finds gh only: the publish itself is gh's authentication check, so
		// publishTrackedLabelSource prints the gist note once a gist exists.
		if err := labelhost.EnsureGistAvailable(); err != nil {
			return nil, err
		}
	} else {
		fmt.Fprintf(errOut, "Publishing labels via hook: %s\n", hookCmd)
	}

	prior := append(labelhost.RecordedURLs(), labelhost.RetiredURLs()...)
	if err := labelhost.GC(ttl, hookCmd); err != nil {
		fmt.Fprintf(errOut, "Warning: label cleanup failed: %v\n", err)
	}
	return prior, nil
}

// dropStaleLabelSources removes label sources that no longer describe a layer
// whose segments were just replaced: sources crantcli deleted, which saved
// states still carry, and the built-in template's own label source, which
// labels the template's segments. Sources crantcli never published stay.
func dropStaleLabelSources(errOut io.Writer, layer map[string]interface{}) {
	stale := append(labelhost.RetiredURLs(), nglstate.TemplateSecondarySourceURLs()...)
	if removed := nglstate.RemoveSources(layer, stale); removed > 0 {
		fmt.Fprintf(errOut, "Removed %d stale label source(s) from the layer\n", removed)
	}
}

// publishTrackedLabelSource publishes labels and records the source for cleanup.
// A recording failure is reported but does not prevent use of the source.
func publishTrackedLabelSource(errOut io.Writer, info []byte, hookCmd string) (labelhost.Published, error) {
	pub, err := labelhost.Publish(hookCmd, info)
	if err != nil {
		return labelhost.Published{}, fmt.Errorf("publishing labels: %w", err)
	}
	if hookCmd == "" {
		fmt.Fprintln(errOut, "Note: --labels publishes the queried root IDs and their labels/tags to an unlisted GitHub gist; it is reachable by anyone who has the resulting state URL.")
	}
	if err := labelhost.Record(pub); err != nil {
		fmt.Fprintf(errOut, "Warning: could not record label source for cleanup: %v\n", err)
	}
	return pub, nil
}
