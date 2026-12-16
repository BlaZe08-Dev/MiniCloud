package storage

import (
	"context"
	"encoding/json"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
)

// Audit events (ADR-0025 Section 9, migration 000017). Each row is written by the repository method
// that makes the change, in the same transaction (PostgreSQL) or under the same lock (memory), so an
// action and its audit row commit together. No code path updates a row; the only delete is the
// retention sweep (DeleteExpiredAuditEvents). Never put a raw token, digest, key or CSR in a row.

// Audit event names (Section 9.1).
const (
	AuditAdminBootstrap     = "admin.bootstrap"
	AuditClientCreated      = "client.created"
	AuditClientDisabled     = "client.disabled"
	AuditTokenCreated       = "token.created"
	AuditTokenRevoked       = "token.revoked"
	AuditEnrollTokenCreated = "enroll_token.created"
	AuditEnrollTokenRevoked = "enroll_token.revoked"
	AuditNodeEnrolled       = "node.enrolled"
	AuditNodeApproved       = "node.approved"
	AuditNodeRenewed        = "node.renewed"
	AuditNodeRevoked        = "node.revoked"
	AuditContainerSubmitted = "container.submitted"
	AuditWorkerDrained      = "worker.drained"   // ADR-0026 Section 7.2
	AuditWorkerUndrained    = "worker.undrained" // ADR-0026 Section 7.2
)

const (
	// ContainerTaskType is executor/container.TaskName; storage may not import the executor.
	ContainerTaskType = "container"
	// JobEventActorClientDetail is the job_events details key naming the acting client of a submit
	// or cancel (Section 9.1: no second copy in audit_events).
	JobEventActorClientDetail = "actor_client_id"
	// GET /v1/admin/audit page size.
	DefaultAuditListLimit = 100
	MaxAuditListLimit     = 1000
)

// Actor kinds. A request's actor is set by the API middleware (WithActor); enrollment is acted by the
// enrollment token (its ID), bootstrap by the coordinator command line.
const (
	ActorClient      = "client"
	ActorNode        = "node"
	ActorEnrollToken = "enroll_token"
	ActorCLI         = "cli"
	ActorSystem      = "system" // no actor in the context: a direct repository call (tests, tools)
)

// Actor is who did an audited action.
type Actor struct {
	Kind string
	ID   string
}

type actorKey struct{}

// WithActor returns ctx carrying a, read by the repository when it writes audit and job events.
func WithActor(ctx context.Context, a Actor) context.Context {
	return context.WithValue(ctx, actorKey{}, a)
}

// ActorFrom returns the actor of ctx, ActorSystem with an empty ID when none was set.
func ActorFrom(ctx context.Context) Actor {
	if a, ok := ctx.Value(actorKey{}).(Actor); ok {
		return a
	}
	return Actor{Kind: ActorSystem}
}

// ActorClientDetails adds actor_client_id to details when the actor of ctx is an API client, and
// returns details unchanged otherwise (auth off: job events stay as they were).
func ActorClientDetails(ctx context.Context, details map[string]any) map[string]any {
	if a := ActorFrom(ctx); a.Kind == ActorClient {
		if details == nil {
			details = map[string]any{}
		}
		details[JobEventActorClientDetail] = a.ID
	}
	return details
}

// AuditEvent is one audit_events row.
type AuditEvent struct {
	ID        int64          `json:"id"`
	At        time.Time      `json:"at"`
	ActorKind string         `json:"actor_kind"`
	ActorID   string         `json:"actor_id"`
	Event     string         `json:"event"`
	Target    string         `json:"target"`
	Details   map[string]any `json:"details"`
}

// NewAuditEvent returns the event with the actor of ctx; At and ID are set when it is stored.
func NewAuditEvent(ctx context.Context, event, target string, details map[string]any) *AuditEvent {
	a := ActorFrom(ctx)
	if details == nil {
		details = map[string]any{}
	}
	return &AuditEvent{ActorKind: a.Kind, ActorID: a.ID, Event: event, Target: target, Details: details}
}

// BootstrapAudit is the admin.bootstrap event; bootstrap only runs from the coordinator command line.
func BootstrapAudit(c *APIClient, tok *APIToken) *AuditEvent {
	return &AuditEvent{ActorKind: ActorCLI, ActorID: "coordinator admin bootstrap", Event: AuditAdminBootstrap, Target: c.ID,
		Details: map[string]any{"name": c.Name, "token_id": tok.ID}}
}

// EnrollAudit is the node.enrolled event: the actor is the enrollment token that was used (its ID,
// never the token or its digest).
func EnrollAudit(tokenID string, cred *NodeCredential) *AuditEvent {
	return &AuditEvent{ActorKind: ActorEnrollToken, ActorID: tokenID, Event: AuditNodeEnrolled, Target: cred.NodeID,
		Details: CredDetails(cred, "display_name", cred.DisplayName)}
}

// CredDetails names a credential by serial and fingerprint, plus extra key/value pairs.
func CredDetails(c *NodeCredential, kv ...string) map[string]any {
	d := map[string]any{"serial": c.Serial, "fingerprint": c.Fingerprint.String()}
	for i := 0; i+1 < len(kv); i += 2 {
		d[kv[i]] = kv[i+1]
	}
	return d
}

// EnrollTokenDetails is the enroll_token.created details: the node a bound token is for.
func EnrollTokenDetails(t *EnrollmentToken) map[string]any {
	if t.NodeID != nil {
		return map[string]any{"node_id": *t.NodeID}
	}
	return nil
}

// RevokeNodeDetails is the node.revoked details: was_pending marks a rejection (Section 6.2 step 8).
func RevokeNodeDetails(wasPending bool, revoked int) map[string]any {
	return map[string]any{"was_pending": wasPending, "credentials_revoked": revoked}
}

// ContainerAudit is the container.submitted event (who, job ID, image), written by SubmitJob for a
// container job. Hook for slice V3-2g: until it registers the task type, no container job is submitted.
func ContainerAudit(ctx context.Context, job *domain.Job) *AuditEvent {
	var p struct {
		Image string `json:"image"`
	}
	_ = json.Unmarshal(job.Payload, &p) // the executor validates the payload; "" when it names no image
	return NewAuditEvent(ctx, AuditContainerSubmitted, job.ID, map[string]any{"image": p.Image})
}

// WorkerDrainAudit is the worker.drained or worker.undrained event: the worker, and its node when known.
func WorkerDrainAudit(ctx context.Context, workerID string, nodeID *string, drain bool) *AuditEvent {
	event, details := AuditWorkerUndrained, map[string]any{}
	if drain {
		event = AuditWorkerDrained
	}
	if nodeID != nil {
		details["node_id"] = *nodeID
	}
	return NewAuditEvent(ctx, event, workerID, details)
}
