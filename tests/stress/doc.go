// Package stress holds the GATE-3 release-gate stress tests. They are in stress_test.go behind the
// stress build tag, so make gate, make test-db and make test-security never compile them; run them
// with make test-stress. This untagged file only keeps the package non-empty for go vet ./...
package stress
