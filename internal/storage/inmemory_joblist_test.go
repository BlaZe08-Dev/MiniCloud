package storage_test

import (
	"testing"

	"github.com/BlaZe08-Dev/MiniCloud/internal/storage"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage/storagetest"
)

func TestInMemory_ListJobs(t *testing.T) {
	storagetest.RunJobListConformance(t, func(t *testing.T) storagetest.AuthRepo { return storage.NewInMemoryRepository() })
}
