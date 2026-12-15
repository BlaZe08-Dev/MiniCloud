package coordinator

import (
	"slices"

	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
	"github.com/BlaZe08-Dev/MiniCloud/internal/executor"
	"github.com/BlaZe08-Dev/MiniCloud/internal/executor/container"
)

// NewTaskRegistry is the coordinator's task registry (ADR-0025 Section 7.4, ADR-0024 OD-30 C): the
// in-process tasks, plus container only when authOn (MINICLOUD_AUTH_MODE=on) and containerEnabled
// (MINICLOUD_CONTAINER_JOBS_ENABLED=true), checking images against allowedImages at submit. In any
// other combination task_type container is unknown (400 UNKNOWN_TASK_TYPE).
func NewTaskRegistry(authOn, containerEnabled bool, allowedImages []string) *executor.Registry {
	reg := executor.NewRegistry()
	if authOn && containerEnabled {
		reg.Register(&container.Task{Config: container.Config{AllowedImages: slices.Clone(allowedImages)}})
	}
	return reg
}

// requirementsValidator is a task whose payload must be checked together with the job's requirements
// at submit (the container task's joined limits, ADR-0024 Section 4.2).
type requirementsValidator interface {
	ValidateRequirements(payload []byte, req *domain.Requirements) error
}
