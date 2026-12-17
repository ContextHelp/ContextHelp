package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// Importer kinds RunImporter runs on the server.
const (
	ImporterSlack   = "slack"
	ImporterDropbox = "dropbox"
	ImporterDiscord = "discord"
)

// ImporterRunRequest is the body of POST /api/v1/importers/{kind}/run.
// Which fields apply depends on the kind: slack reads an unpacked export
// directory on the server (ExportDir, Channel), discord an export file
// on the server (ExportFile), dropbox the Dropbox API (AccessToken, Path,
// Cursor, Recursive).
type ImporterRunRequest struct {
	Profile     string     `json:"profile"`
	ExportDir   string     `json:"export_dir,omitempty"`
	ExportFile  string     `json:"export_file,omitempty"`
	Channel     []string   `json:"channel,omitempty"`
	AccessToken string     `json:"access_token,omitempty"`
	Path        string     `json:"path,omitempty"`
	Cursor      string     `json:"cursor,omitempty"`
	Recursive   bool       `json:"recursive,omitempty"`
	Since       *time.Time `json:"since,omitempty"`
	MaxItems    int        `json:"max_items"`
	DryRun      bool       `json:"dry_run"`
}

// ImporterRun is what RunImporter answers: the run (its job, whose ID is
// the run ID) or, for a dry run, the run it would have started.
type ImporterRun struct {
	RunID    string `json:"run_id"`
	DryRun   bool   `json:"dry_run,omitempty"`
	Status   string `json:"status"`
	Pipeline string `json:"pipeline"`
	Profile  string `json:"profile"`
}

// ErrOwnerOnlyImporter is an importer run asked for by a caller other
// than the owner, or with no viewer: slack and discord runs make the
// server read a path the caller names, and a dropbox run stores the
// caller's token in its job. Refused before the request is looked at.
var ErrOwnerOnlyImporter = errors.New("importer runs are owner-only")

// importerPipelines is each kind's pipeline.
var importerPipelines = map[string]string{
	ImporterSlack:   "import.slack",
	ImporterDropbox: "dropbox.sync",
	ImporterDiscord: "import.discord",
}

// RunImporter starts one importer run of kind over one export: an
// importer:<kind> job, admitted, which the worker fans out into one job
// per item. A dry run is admitted too and creates no job. A caller other
// than the owner gets ErrOwnerOnlyImporter, whatever transport reached
// the service. Errors wrap ErrInvalidSubmission for a request the kind
// cannot run.
func (s *Service) RunImporter(ctx context.Context, kind string, req ImporterRunRequest) (ImporterRun, error) {
	if v, ok := sharing.FromContext(ctx); !ok || !v.IsUnrestricted() {
		return ImporterRun{}, ErrOwnerOnlyImporter
	}
	t, err := s.admitLookup(ctx, pathImporter)
	if err != nil {
		return ImporterRun{}, err
	}
	pipelineName, ok := importerPipelines[kind]
	if !ok {
		return ImporterRun{}, fmt.Errorf("%w: unknown importer %q", ErrInvalidSubmission, kind)
	}
	meta, err := importerMeta(kind, req)
	if err != nil {
		return ImporterRun{}, err
	}
	run := ImporterRun{RunID: uuid.New().String(), Pipeline: pipelineName, Profile: req.Profile}
	if req.DryRun {
		run.DryRun, run.Status = true, "dry_run"
		return run, nil
	}
	metaJSON, err := json.Marshal(meta)
	if err != nil {
		return ImporterRun{}, fmt.Errorf("importer %s: encode metadata: %w", kind, err)
	}
	now := time.Now().Truncate(time.Second)
	job := &storage.Job{
		ID:         run.RunID,
		Type:       "importer:" + kind,
		Status:     storage.JobPending,
		Payload:    string(metaJSON),
		Pipeline:   pipelineName,
		Source:     "import:" + kind,
		MaxRetries: 3,
		CreatedAt:  now,
		UpdatedAt:  now,
	}
	if err := s.enqueueAdmitted(ctx, t, job); err != nil {
		return ImporterRun{}, fmt.Errorf("importer %s: %w", kind, err)
	}
	run.Status = string(storage.JobPending)
	return run, nil
}

// importerMeta checks req for kind and builds the job's payload, the
// metadata the importer pipeline reads.
func importerMeta(kind string, req ImporterRunRequest) (map[string]any, error) {
	meta := map[string]any{}
	switch kind {
	case ImporterSlack:
		if req.ExportDir == "" {
			return nil, fmt.Errorf("%w: export_dir is required", ErrInvalidSubmission)
		}
		meta["slack_export_dir"] = req.ExportDir
		if len(req.Channel) > 0 {
			meta["slack_channel_filter"] = req.Channel
		}
	case ImporterDiscord:
		if req.ExportFile == "" {
			return nil, fmt.Errorf("%w: export_file is required", ErrInvalidSubmission)
		}
		meta["discord_export_file"] = req.ExportFile
	case ImporterDropbox:
		if strings.TrimSpace(req.AccessToken) == "" {
			return nil, fmt.Errorf("%w: access_token is required", ErrInvalidSubmission)
		}
		// The Dropbox fetcher has no time filter; a cursor resumes a sync.
		if req.Since != nil {
			return nil, fmt.Errorf("%w: since does not apply to dropbox; use cursor", ErrInvalidSubmission)
		}
		meta["dropbox_token"] = req.AccessToken
		meta["dropbox_path"] = req.Path
		meta["dropbox_recursive"] = req.Recursive
		if req.Cursor != "" {
			meta["dropbox_cursor"] = req.Cursor
		}
	}
	if req.Since != nil {
		meta[kind+"_since"] = req.Since.UTC().Format(time.RFC3339)
	}
	if req.MaxItems > 0 {
		meta[kind+"_max_items"] = req.MaxItems
	}
	if req.Profile != "" {
		meta["profile"] = req.Profile
	}
	return meta, nil
}
