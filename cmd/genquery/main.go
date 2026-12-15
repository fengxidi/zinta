// genquery generates type-safe GORM query builders from model structs.
// Run: go run ./cmd/genquery
package main

import (
	"agentregistry/internal/protocol"

	"gorm.io/gen"
)

func main() {
	g := gen.NewGenerator(gen.Config{
		OutPath: "internal/store/query",
		Mode:    gen.WithDefaultQuery | gen.WithQueryInterface,
	})

	g.ApplyBasic(
		protocol.User{},
		protocol.APIKey{},
		protocol.Agent{},
		protocol.Session{},
		protocol.Turn{},
		protocol.TurnEvent{},
		protocol.IdempotencyRecord{},
		protocol.AuditEntry{},
		protocol.AgentShareRecord{},
	)

	g.Execute()
}
