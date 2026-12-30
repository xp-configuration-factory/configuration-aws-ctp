package main

import (
	"cmp"
	"fmt"

	"k8s.io/utils/ptr"

	"github.com/crossplane/function-sdk-go/resource"

	kubernetesv1alpha1 "dev.upbound.io/models/io/crossplane/m/kubernetes/v1alpha1"
	s3v1beta1 "dev.upbound.io/models/io/upbound/m/aws/s3/v1beta1"
)

const backupAPI = "admin.uxp.upbound.io/v1beta1"

// backup is the S3 bucket for UXP's backups and their configuration in the
// cluster. The Objects don't wait for UXP: they fail until it has installed its
// CRDs, and provider-kubernetes tries again.
type backup struct{ noValidate }

func (backup) Build(in *input) (built, error) {
	if !in.backup.enabled {
		return built{}, nil
	}
	models := map[resource.Name]any{
		keyBackupBucket:      backupBucket(in, in.backup.bucket, in.backup.bucketRegion),
		keyBackupConfig:      backupConfig(in, backupConfigName(in), in.backup.bucket, in.backup.bucketRegion),
		keyBackupRBAC:        object(in, storeConfigsRole()),
		keyBackupRBACBinding: object(in, storeConfigsRoleBinding()),
	}
	if in.backup.schedule != "" {
		models[keyBackupSchedule] = object(in, map[string]any{
			"apiVersion": backupAPI,
			"kind":       "BackupSchedule",
			"metadata":   map[string]any{"name": in.id + "-schedule"},
			"spec": map[string]any{
				"schedule":  in.backup.schedule,
				"configRef": map[string]any{"name": backupConfigName(in)},
				// These can run again in the control plane that is restored from
				// the backup: a Restore puts an older state back, a Backup or a
				// BackupSchedule saves a snapshot of the half-restored state.
				"excludedResources": []any{
					"backups.admin.uxp.upbound.io",
					"backupschedules.admin.uxp.upbound.io",
					"restores.admin.uxp.upbound.io",
				},
			},
		})
	}
	messages := gate(in, models, in.backup.located, locationSet, keyBackupBucket, keyBackupConfig, keyBackupSchedule)
	if in.movesBucket() {
		messages = append(messages, moveBucket(in, models)...)
	}
	resources, err := toComposedResources(in, models)
	return built{resources: resources, messages: messages}, err
}

// locationSet is what a gate waits for that backup.location opens.
const locationSet = "backup.location is the ARN of an S3 bucket"

func backupConfigName(in *input) string { return in.id + "-backup" }

// movesBucket reports whether the Bucket that is there is for another bucket than
// the location. The provider refuses to change the name of a bucket, and as long as
// it runs it goes on with the old one, whatever the external name says. So this
// Bucket has to go before there can be one for the location. Without a location the
// backup is in the bucket that is there.
func (in *input) movesBucket() bool {
	return in.reportedBucket != "" && in.reportedBucket != in.backup.bucket
}

// moveBucket takes the Bucket for the old bucket out of models, so that Crossplane
// deletes it. The old bucket has backups, so that waits until the Bucket has no
// Delete in its policies, which an earlier version of the package can have given it.
func moveBucket(in *input, models map[resource.Name]any) []string {
	models[keyBackupBucket] = backupBucket(in, in.reportedBucket, cmp.Or(in.reportedBucketRegion, in.backup.bucketRegion))
	if in.managementMode == modeDeprovision {
		// It stays on the way out: a new bucket would only be left behind.
		return nil
	}
	if in.forbids(keyBackupBucket, "Delete") {
		delete(models, keyBackupBucket)
	}
	return []string{fmt.Sprintf("%s: composed for the bucket %s once the one for %s is gone; the bucket %s stays, with its backups",
		keyBackupBucket, in.backup.bucket, in.reportedBucket, in.reportedBucket)}
}

// backupBucket is created when it is missing and never deleted. No mode has
// Delete, so the backups survive their control plane.
func backupBucket(in *input, name, region string) *s3v1beta1.Bucket {
	policies := []string{"Observe", "Create", "Update", "LateInitialize"}
	switch in.managementMode {
	case modeObserveOnly:
		policies = []string{"Observe"}
	case modeDeprovision:
		// Create stays as on every other resource, so that a missing bucket
		// doesn't keep the XR from becoming ready.
		policies = []string{"Observe", "Create"}
	}
	return &s3v1beta1.Bucket{
		Metadata: annotated(map[string]string{externalNameAnnotation: name}),
		Spec: &s3v1beta1.BucketSpec{
			ManagementPolicies: policyItems[s3v1beta1.BucketSpecManagementPoliciesItem](policies),
			ProviderConfigRef:  awsProviderConfig[s3v1beta1.BucketSpecProviderConfigRef](in),
			ForProvider: &s3v1beta1.BucketSpecForProvider{
				Region: ptr.To(region),
				Tags:   identityTags(in, keyBackupBucket),
			},
		},
	}
}

// backupConfig tells UXP where a bucket is. The S3 client fails without an
// endpoint, and with a region that isn't the bucket's. Without any region it
// asks S3 for it, which takes s3:GetBucketLocation. InjectedIdentity is the role
// of UXP's controller.
func backupConfig(in *input, name, bucket, region string) *kubernetesv1alpha1.Object {
	config := map[string]any{"endpoint": "s3.amazonaws.com"}
	if region != "" {
		config["region"] = region
	}
	return object(in, map[string]any{
		"apiVersion": backupAPI,
		"kind":       "BackupConfig",
		"metadata":   map[string]any{"name": name},
		"spec": map[string]any{
			"objectStorage": map[string]any{
				"provider":    "AWS",
				"bucket":      bucket,
				"credentials": map[string]any{"source": "InjectedIdentity"},
				"config":      config,
			},
		},
	})
}

const storeConfigsRoleName = "upbound-backup-storeconfigs"

// storeConfigsRole lets UXP's controller read StoreConfigs. A backup exports
// every Crossplane resource, and the role that the chart gives the controller
// leaves these out, so without it a backup fails.
func storeConfigsRole() map[string]any {
	return map[string]any{
		"apiVersion": "rbac.authorization.k8s.io/v1",
		"kind":       "ClusterRole",
		"metadata":   map[string]any{"name": storeConfigsRoleName},
		"rules": []any{
			map[string]any{
				"apiGroups": []any{"secrets.crossplane.io"},
				"resources": []any{"storeconfigs"},
				"verbs":     []any{"get", "list"},
			},
		},
	}
}

func storeConfigsRoleBinding() map[string]any {
	return map[string]any{
		"apiVersion": "rbac.authorization.k8s.io/v1",
		"kind":       "ClusterRoleBinding",
		"metadata":   map[string]any{"name": storeConfigsRoleName},
		"roleRef": map[string]any{
			"apiGroup": "rbac.authorization.k8s.io",
			"kind":     "ClusterRole",
			"name":     storeConfigsRoleName,
		},
		"subjects": []any{
			map[string]any{"kind": "ServiceAccount", "name": uxpController, "namespace": uxpNamespace},
		},
	}
}
