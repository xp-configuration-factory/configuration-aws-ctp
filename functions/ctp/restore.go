package main

import (
	"fmt"

	"github.com/crossplane/function-sdk-go/resource"
)

// restore brings UXP back from the backup in backup.installFrom, once. A restore
// overwrites what is in the cluster, so a second one would put an old state over
// the current one.
type restore struct{ noValidate }

func (restore) Build(in *input) (built, error) {
	if !in.backup.restores() {
		return built{}, nil
	}
	models := map[resource.Name]any{}
	if source := in.backup.foreignSource(); source != "" {
		models[keyBackupSourceConfig] = backupConfig(in, restoreConfigName(in), source, "")
	}
	needs := fmt.Sprintf("uxp-release is deployed with the backup role, %s and %s are ready, and a requested license is installed",
		keyBackupPolicyAttachment, restoreConfigKey(in))
	var messages []string
	switch refused := refusedRestore(in); {
	case in.managementMode == modeDeprovision:
		// Nothing is restored on the way out. The Restore stays when its Object goes.
	case refused != nil && !in.restorable:
		models[keyBackupRestore] = watched(in, restorePolicies(in), refused)
		messages = []string{fmt.Sprintf("%s: replaced once %s", keyBackupRestore, needs)}
	case in.restorable || in.exists(keyBackupRestore):
		models[keyBackupRestore] = watched(in, restorePolicies(in), map[string]any{
			"apiVersion": backupAPI,
			"kind":       "Restore",
			"metadata":   map[string]any{"name": in.id + "-restore"},
			"spec": map[string]any{
				"configRef":  map[string]any{"name": restoreConfigName(in)},
				"backupName": in.backup.restoreName,
			},
		})
	default:
		messages = []string{fmt.Sprintf("%s: composed once %s", keyBackupRestore, needs)}
	}
	resources, err := toComposedResources(in, models)
	return built{resources: resources, messages: messages}, err
}

// refusedRestore is the manifest in the Object that earlier versions of the
// package left, or nil. UXP refuses that Restore, because it has no backupName.
// A valid one in its place would be created at once, so the Object keeps this one
// until UXP's controller can read the backup.
func refusedRestore(in *input) map[string]any {
	manifest := in.observedObject(keyBackupRestore, "spec.forProvider.manifest")
	if stringAt(manifest, "spec.backupName") != "" {
		return nil
	}
	return manifest
}

// restorePolicies let the Object create the Restore, but never change it or
// delete it, so that it is still there when the Object is composed again. Once
// there was one, the Object doesn't create another, also not when somebody
// deletes it in the cluster.
func restorePolicies(in *input) []string {
	if in.restored || in.managementMode == modeObserveOnly {
		return []string{"Observe"}
	}
	return []string{"Observe", "Create"}
}

// restoreConfigKey is the BackupConfig that the Restore reads from.
func restoreConfigKey(in *input) resource.Name {
	if in.backup.foreignSource() != "" {
		return keyBackupSourceConfig
	}
	return keyBackupConfig
}

func restoreConfigName(in *input) string {
	if in.backup.foreignSource() != "" {
		return in.id + "-backup-source"
	}
	return backupConfigName(in)
}
