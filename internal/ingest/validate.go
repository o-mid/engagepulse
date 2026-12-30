package ingest

import (
	"fmt"
	"strings"

	"github.com/o-mid/engagepulse/internal/domain"
)

const MaxIDLength = 128

func ValidateEvent(evt domain.Event) error {
	if err := requireID("event_id", evt.EventID); err != nil {
		return err
	}
	if err := requireID("tenant_id", evt.TenantID); err != nil {
		return err
	}
	if err := requireID("player_id", evt.PlayerID); err != nil {
		return err
	}
	switch evt.Type {
	case domain.EventDeposit, domain.EventBetPlaced, domain.EventSessionHeartbeat:
	default:
		return fmt.Errorf("unsupported event type %q", evt.Type)
	}
	if evt.Type == domain.EventDeposit || evt.Type == domain.EventBetPlaced {
		if evt.Amount <= 0 {
			return fmt.Errorf("amount must be positive for %s", evt.Type)
		}
	}
	if evt.SchemaVersion != 0 && evt.SchemaVersion != domain.EventSchemaV1 {
		return fmt.Errorf("unsupported schema_version %d", evt.SchemaVersion)
	}
	return nil
}

func requireID(field, value string) error {
	if strings.TrimSpace(value) == "" {
		return fmt.Errorf("%s is required", field)
	}
	if len(value) > MaxIDLength {
		return fmt.Errorf("%s is too long", field)
	}
	return nil
}
