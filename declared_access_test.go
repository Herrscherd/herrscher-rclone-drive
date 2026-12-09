package rclonedrive

import (
	"testing"

	contracts "github.com/Herrscherd/herrscher-contracts"
)

func TestEachOperationDeclaresTheFolderAndLevelItReaches(t *testing.T) {
	want := map[string]contracts.Access{
		operationLs:    {Resource: contracts.ResourceFolder, Level: contracts.LevelRead},
		operationRead:  {Resource: contracts.ResourceFolder, Level: contracts.LevelRead},
		operationWrite: {Resource: contracts.ResourceFolder, Level: contracts.LevelWrite},
	}
	operations := Connector().Operations()
	if len(operations) != len(want) {
		t.Fatalf("the connector declares %d operations, want %d", len(operations), len(want))
	}
	for _, spec := range operations {
		if got := spec.Access(); got != want[spec.Name] {
			t.Errorf("operation %q declares %+v, want %+v", spec.Name, got, want[spec.Name])
		}
	}
}
