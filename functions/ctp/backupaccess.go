package main

import (
	"k8s.io/utils/ptr"

	"github.com/crossplane/function-sdk-go/resource"

	iamv1beta1 "dev.upbound.io/models/io/upbound/m/aws/iam/v1beta1"
)

// backupAccess gives UXP's controller access to the bucket of its backups: an
// IAM role that its service account assumes through the cluster's OIDC provider.
// It also restores a backup, which needs that access.
type backupAccess struct{ noValidate }

func (backupAccess) Build(in *input) (built, error) {
	if !in.backup.enabled {
		return built{}, nil
	}
	if in.oidcHost == "" || !in.deployed[keyUXPRelease] {
		return built{messages: []string{"access to the backup bucket: composed once eks-cluster reports its OIDC issuer and uxp-release is deployed"}}, nil
	}
	models := map[resource.Name]any{
		keyOIDCProvider: &iamv1beta1.OpenIDConnectProvider{
			Spec: &iamv1beta1.OpenIDConnectProviderSpec{
				ProviderConfigRef: awsProviderConfig[iamv1beta1.OpenIDConnectProviderSpecProviderConfigRef](in),
				ForProvider: &iamv1beta1.OpenIDConnectProviderSpecForProvider{
					URL:            ptr.To("https://" + in.oidcHost),
					ClientIDList:   &[]string{"sts.amazonaws.com"},
					ThumbprintList: &[]string{"9e99a48a9960b14926bb7f3b02e22da2b0ab7280"},
					Tags:           identityTags(in, keyOIDCProvider),
				},
			},
		},
		keyBackupRole: iamRole(in, keyBackupRole,
			serviceAccountTrustPolicy(in.oidcProviderARN, in.oidcHost, uxpNamespace, uxpController)),
		keyBackupPolicy: iamPolicy(in, keyBackupPolicy, bucketPolicy(in.backup.bucket)),
		keyBackupPolicyAttachment: rolePolicyAttachment(in, &iamv1beta1.RolePolicyAttachmentSpecForProvider{
			RoleRef: &iamv1beta1.RolePolicyAttachmentSpecForProviderRoleRef{Name: ptr.To(in.objectName(keyBackupRole))},
			// By name: a selector could find the policy of the load balancer controller.
			PolicyArnRef: &iamv1beta1.RolePolicyAttachmentSpecForProviderPolicyArnRef{Name: ptr.To(in.objectName(keyBackupPolicy))},
		}),
		// These two patch what the chart of UXP installed. Neither is needed for
		// the role: the values of uxp-release set it and replace the pod, which the
		// second never did. They stay because in mode Full an Object that is no
		// longer composed deletes its target, here UXP's controller.
		keyBackupServiceAccount: object(in, map[string]any{
			"apiVersion": "v1",
			"kind":       "ServiceAccount",
			"metadata": map[string]any{
				"name":        uxpController,
				"namespace":   uxpNamespace,
				"annotations": map[string]any{roleARNAnnotation: in.backupRoleARN},
			},
		}),
		keyControllerRestart: object(in, map[string]any{
			"apiVersion": "apps/v1",
			"kind":       "Deployment",
			"metadata": map[string]any{
				"name":      uxpController,
				"namespace": uxpNamespace,
				// Literal text: nothing evaluates it.
				"annotations": map[string]any{"kubectl.kubernetes.io/restartedAt": "{{ now }}"},
			},
		}),
	}
	if in.backup.restoreBucket != "" && in.backup.restoreName != "" {
		models[keyBackupRestore] = object(in, map[string]any{
			"apiVersion": backupAPI,
			"kind":       "Restore",
			"metadata":   map[string]any{"name": in.id + "-restore"},
			"spec": map[string]any{
				"backupRef":      map[string]any{"name": in.backup.restoreName},
				"backupLocation": backupStorage(in, in.backup.restoreBucket),
			},
		})
	}
	resources, err := toComposedResources(in, models)
	return built{resources: resources}, err
}
