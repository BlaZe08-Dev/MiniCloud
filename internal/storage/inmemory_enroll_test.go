package storage_test

import (
	"testing"

	"github.com/BlaZe08-Dev/MiniCloud/internal/storage"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage/storagetest"
)

// TestConformance_Enroll runs the V3-2c enrollment and node credential cases on the in-memory repository.
func TestConformance_Enroll(t *testing.T) {
	storagetest.RunEnrollConformance(t, func(t *testing.T) storagetest.AuthRepo { return storage.NewInMemoryRepository() })
}
