package http

import "net/http"

// This file is the one place exempt routes are pinned (ADR-093 §2).
// ADR-093 Attachment A is generated from the owner waivers below; a
// change to one changes the other in the same commit. The list only
// shrinks: a pinned row whose route gains a command is deleted in the
// commit that adds the command.

// Owner waivers (ADR-093 Attachment A), one per group.
var (
	waiverEntities = ExemptOwnerWaiver{Group: "W-ent", Until: day(2027, 2, 28),
		FollowUp: "ctxt find --graph, ctxt entity pull, ctxt registry sync, pending, approve, reject over the entity routes"}
	waiverImporters = ExemptOwnerWaiver{Group: "W-imp", Until: day(2027, 2, 28),
		FollowUp: "ctxt feed sync --all, ctxt import dropbox, slack, discord --server, ctxt import status"}
	waiverReminders = ExemptOwnerWaiver{Group: "W-rem", Until: day(2027, 2, 28),
		FollowUp: "ctxt remind system list, dismiss over the system reminder routes"}
	waiverWatches = ExemptOwnerWaiver{Group: "W-watch", Until: day(2027, 3, 31),
		FollowUp: "ctxt watch server add, list, show, edit, rm, pause, resume, files over /watches"}
	waiverAliases = ExemptOwnerWaiver{Group: "W-alias", Until: day(2027, 2, 28),
		FollowUp: "ctxt alias add, list, show, rm over /aliases"}
	waiverSavedSearches = ExemptOwnerWaiver{Group: "W-saved", Until: day(2027, 2, 28),
		FollowUp: "ctxt search save, list, show, rm over /saved-searches"}
	waiverSharing = ExemptOwnerWaiver{Group: "W-share", Until: day(2027, 3, 31),
		FollowUp: "ctxt share ticket, share audience, share grant, share ceiling, auth key policy commands over the sharing routes"}
	waiverDataSubject = ExemptOwnerWaiver{Group: "W-share-ds", Until: day(2027, 1, 31),
		FollowUp: "ctxt auth delete-self and ctxt auth subscriptions list, rm over the self routes"}
)

// Permanent exemptions (ADR-093 §5).
var (
	permanentFederationPush = ExemptPermanent{Category: PermanentFederationPush,
		Reason: "instance-to-instance protocol sent by dpkms serve; a command would be a CLI speaking the peer protocol to itself"}
	permanentUISession = ExemptPermanent{Category: PermanentUISession,
		Reason: "browser cookie session lifecycle; ctxt ui already mints the login code"}
	permanentMCP = ExemptPermanent{Category: PermanentMCP,
		Reason: "an agent protocol with its own tool dispatch"}
	permanentStewardElevation = ExemptPermanent{Category: PermanentStewardElevation,
		Reason: "browser-session only by design: an API credential never elevates, so a command would weaken that boundary"}
)

// Routes whose command lands later on this branch, by the command each
// waits for.
var (
	pendingCaptureCommands = ExemptPendingCommand{Command: "ctxt capture page, selection, element, item, preview, recent"}
	pendingHighlightsItems = ExemptPendingCommand{Command: "ctxt capture highlights and ctxt items <list-id>"}
	pendingSuggestRelated  = ExemptPendingCommand{Command: "ctxt suggest tags, ctxt suggest mentions and ctxt related --draft"}
	pendingStanceSpread    = ExemptPendingCommand{Command: "ctxt entity stance <slug>"}
	pendingProfiles        = ExemptPendingCommand{Command: "ctxt profile list"}
	pendingExtensionDebt   = ExemptPendingCommand{Command: "ctxt tags, ctxt events --follow and ctxt history list, clear"}
)

// maxOwnerWaivers is the number of owner-waived rows granted. It only
// goes down.
const maxOwnerWaivers = 40

var pinnedExemptions = func() []PinnedExemption {
	get, post, put, patch, del := http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete
	return []PinnedExemption{
		{get, "/search/graph", waiverEntities},
		{post, "/entities/{slug}/pull", waiverEntities},
		{post, "/entities/registry-sync", waiverEntities},
		{get, "/entities/registry-pending", waiverEntities},
		{post, "/entities/registry-pending/approve", waiverEntities},
		{post, "/entities/registry-pending/reject", waiverEntities},
		{post, "/feeds/sync", waiverImporters},
		{post, "/importers/dropbox/run", waiverImporters},
		{post, "/importers/slack/run", waiverImporters},
		{post, "/importers/discord/run", waiverImporters},
		{get, "/importers/runs/{id}", waiverImporters},
		{get, "/system/reminders", waiverReminders},
		{post, "/system/reminders/{id}/dismiss", waiverReminders},
		{post, "/watches", waiverWatches},
		{get, "/watches", waiverWatches},
		{get, "/watches/{id}", waiverWatches},
		{patch, "/watches/{id}", waiverWatches},
		{del, "/watches/{id}", waiverWatches},
		{post, "/watches/{id}/pause", waiverWatches},
		{post, "/watches/{id}/resume", waiverWatches},
		{get, "/watches/{id}/files", waiverWatches},
		{post, "/aliases", waiverAliases},
		{get, "/aliases", waiverAliases},
		{get, "/aliases/{alias}", waiverAliases},
		{del, "/aliases/{alias}", waiverAliases},
		{post, "/saved-searches", waiverSavedSearches},
		{get, "/saved-searches", waiverSavedSearches},
		{get, "/saved-searches/{name}", waiverSavedSearches},
		{del, "/saved-searches/{name}", waiverSavedSearches},
		{post, "/share/signup-tickets", waiverSharing},
		{get, "/share/signup-tickets", waiverSharing},
		{del, "/share/signup-tickets/{id}", waiverSharing},
		{get, "/self/subscriptions", waiverDataSubject},
		{del, "/self/subscriptions/{topic}", waiverDataSubject},
		{del, "/self", waiverDataSubject},
		{get, "/share/audiences/{audience}", waiverSharing},
		{get, "/share/grants", waiverSharing},
		{get, "/principals/{id}/ceiling", waiverSharing},
		{put, "/share/keys/{key}/policy", waiverSharing},
		{put, "/self/keys/{key}/policy", waiverSharing},

		{post, "/federation/push", permanentFederationPush},
		{"", "/mcp/", permanentMCP},
		{"", "/mcp", permanentMCP},
		{del, "/ui/session", permanentUISession},
		{post, "/steward/grants/{id}/elevate", permanentStewardElevation},
		{del, "/steward/grants/{id}/elevate", permanentStewardElevation},

		{get, "/tags", pendingExtensionDebt},
		{get, "/suggest/tags", pendingSuggestRelated},
		{post, "/suggest/tags", pendingSuggestRelated},
		{get, "/suggest/mentions", pendingSuggestRelated},
		{post, "/suggest/mentions", pendingSuggestRelated},
		{post, "/related", pendingSuggestRelated},
		{get, "/entities/{slug}/stance", pendingStanceSpread},
		{get, "/events", pendingExtensionDebt},
		{post, "/capture/page", pendingCaptureCommands},
		{post, "/capture/selection", pendingCaptureCommands},
		{post, "/capture/element", pendingCaptureCommands},
		{post, "/capture/item", pendingCaptureCommands},
		{post, "/capture/preview", pendingCaptureCommands},
		{get, "/capture/recent", pendingCaptureCommands},
		{get, "/captures", pendingHighlightsItems},
		{get, "/lists/{id}/items", pendingHighlightsItems},
		{get, "/profiles", pendingProfiles},
		{get, "/search-history", pendingExtensionDebt},
		{del, "/search-history", pendingExtensionDebt},
	}
}()

// messageTextWaiver is ADR-093 Attachment B. Sites is what
// TestMessageTextWaiver's finder reports; it only shrinks.
var messageTextWaiver = MessageTextWaiver{
	Until:    day(2027, 3, 31),
	FollowUp: "generic message and request id in every remaining 500 body and the search 400; then remove the string backstop",
	Sites: []MessageTextSite{
		{File: "handlers_aliases.go", Func: "writeAliasError"},
		{File: "handlers_audit_log.go", Func: "ListAuditLog"},
		{File: "handlers_discord.go", Func: "RunDiscordImport"},
		{File: "handlers_dropbox.go", Func: "RunDropboxImport"},
		{File: "handlers_edges.go", Func: "CreateEdge"},
		{File: "handlers_edges.go", Func: "ObjectEdges"},
		{File: "handlers_edges.go", Func: "DeleteEdges"},
		{File: "handlers_entities.go", Func: "ListEntities"},
		{File: "handlers_entities.go", Func: "GetEntity"},
		{File: "handlers_entities.go", Func: "ResolveEntity"},
		{File: "handlers_entities.go", Func: "EntityBacklinks"},
		{File: "handlers_entity_pull.go", Func: "PullEntity"},
		{File: "handlers_entity_pull.go", Func: "SyncRegistryEntities"},
		{File: "handlers_expiry.go", Func: "SetObjectExpiry"},
		{File: "handlers_expiry.go", Func: "ClearObjectExpiry"},
		{File: "handlers_federation.go", Func: "FederationPush"},
		{File: "handlers_feeds.go", Func: "CreateFeed"},
		{File: "handlers_feeds.go", Func: "ListFeeds"},
		{File: "handlers_feeds.go", Func: "SyncFeed"},
		{File: "handlers_feeds.go", Func: "SyncAllFeeds"},
		{File: "handlers_feeds.go", Func: "DeleteFeed"},
		{File: "handlers_holds.go", Func: "ListHolds"},
		{File: "handlers_holds.go", Func: "PlaceHold"},
		{File: "handlers_holds.go", Func: "ReleaseHold"},
		{File: "handlers_import.go", Func: "CreateImport"},
		{File: "handlers_inbox.go", Func: "ListInbox"},
		{File: "handlers_inbox.go", Func: "ListInboxQueue"},
		{File: "handlers_inbox.go", Func: "ClearInbox"},
		{File: "handlers_inbox.go", Func: "writeInboxItemError"},
		{File: "handlers_jobs.go", Func: "ListJobs"},
		{File: "handlers_jobs.go", Func: "RetryJob"},
		{File: "handlers_pages.go", Func: "ListPages"},
		{File: "handlers_pages.go", Func: "GetPage"},
		{File: "handlers_pages.go", Func: "RefreshPage"},
		{File: "handlers_pipelines.go", Func: "CreatePipeline"},
		{File: "handlers_pipelines.go", Func: "ListPipelines"},
		{File: "handlers_pipelines.go", Func: "DeletePipeline"},
		{File: "handlers_pipelines.go", Func: "ArchivePipeline"},
		{File: "handlers_pipelines.go", Func: "UnarchivePipeline"},
		{File: "handlers_registries.go", Func: "FetchRegistry"},
		{File: "handlers_registries.go", Func: "UpdateRegistry"},
		{File: "handlers_registries.go", Func: "ListRegistries"},
		{File: "handlers_registry_pending.go", Func: "ListPendingEntities"},
		{File: "handlers_registry_pending.go", Func: "pendingAction"},
		{File: "handlers_retrieve.go", Func: "Retrieve"},
		{File: "handlers_search.go", Func: "Search"},
		{File: "handlers_search_graph.go", Func: "SearchGraph"},
		{File: "handlers_share_audit.go", Func: "ListShareAudit"},
		{File: "handlers_slack.go", Func: "RunSlackImport"},
		{File: "handlers_stats.go", Func: "Stats"},
		{File: "handlers_steps.go", Func: "ListSteps"},
		{File: "handlers_steps.go", Func: "InstallStep"},
		{File: "handlers_steps.go", Func: "UninstallStep"},
		{File: "handlers_system.go", Func: "ListReminders"},
		{File: "handlers_system.go", Func: "DismissReminder"},
		{File: "handlers_topic_index.go", Func: "GetTopicIndex"},
		{File: "handlers_topic_index.go", Func: "GetTopicEntries"},
		{File: "handlers_topic_index.go", Func: "RebuildTopicIndex"},
		{File: "handlers_watches.go", Func: "CreateWatch"},
		{File: "handlers_watches.go", Func: "ListWatches"},
		{File: "handlers_watches.go", Func: "GetWatch"},
		{File: "handlers_watches.go", Func: "UpdateWatch"},
		{File: "handlers_watches.go", Func: "DeleteWatch"},
		{File: "handlers_watches.go", Func: "PauseWatch"},
		{File: "handlers_watches.go", Func: "ResumeWatch"},
		{File: "handlers_watches.go", Func: "ListWatchFiles"},
	},
}
