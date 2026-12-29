package main

import (
	"k8s.io/utils/ptr"

	"github.com/crossplane/function-sdk-go/resource"

	iamv1beta1 "dev.upbound.io/models/io/upbound/m/aws/iam/v1beta1"
)

// backupAccess gives UXP's controller access to the bucket of its backups, and to
// the one that it restores from: an IAM role that its service account assumes
// through the cluster's OIDC provider.
type backupAccess struct{ noValidate }

func (backupAccess) Build(in *input) (built, error) {
	if !in.backup.enabled {
		return built{}, nil
	}
	issuerURL := in.observedString(keyOIDCProvider, "spec.forProvider.url")
	if in.oidcHost != "" {
		issuerURL = "https://" + in.oidcHost
	}
	// The policy names the cluster's account, so it takes the ARN and the issuer.
	trustPolicy := in.observedString(keyBackupRole, "spec.forProvider.assumeRolePolicy")
	if in.oidcProviderARN != "" {
		trustPolicy = serviceAccountTrustPolicy(in.oidcProviderARN, in.oidcHost, uxpNamespace, uxpController)
	}
	serviceAccount := map[string]any{"name": uxpController, "namespace": uxpNamespace}
	if in.backupRoleARN != "" {
		serviceAccount["annotations"] = map[string]any{roleARNAnnotation: in.backupRoleARN}
	}

	models := map[resource.Name]any{
		keyOIDCProvider: &iamv1beta1.OpenIDConnectProvider{
			Spec: &iamv1beta1.OpenIDConnectProviderSpec{
				ProviderConfigRef: awsProviderConfig[iamv1beta1.OpenIDConnectProviderSpecProviderConfigRef](in),
				ForProvider: &iamv1beta1.OpenIDConnectProviderSpecForProvider{
					URL:            known(issuerURL),
					ClientIDList:   &[]string{"sts.amazonaws.com"},
					ThumbprintList: &[]string{"9e99a48a9960b14926bb7f3b02e22da2b0ab7280"},
					Tags:           identityTags(in, keyOIDCProvider),
				},
			},
		},
		keyBackupRole: iamRole(in, keyBackupRole, trustPolicy),
		// These two patch what the chart of UXP installed. Neither is needed for
		// the role: the values of uxp-release set it and replace the pod, which the
		// second never did. They stay because one that an earlier version composed
		// can still have Delete in its policies, and would delete its target, UXP's
		// controller, if it were no longer composed.
		keyBackupServiceAccount: patched(in, map[string]any{
			"apiVersion": "v1",
			"kind":       "ServiceAccount",
			"metadata":   serviceAccount,
		}),
		keyControllerRestart: patched(in, map[string]any{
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
	source := in.backup.foreignSource()
	// IAM refuses a policy for no bucket. One that is there and names the bucket of
	// the backups keeps itself, as in.backup.bucket is read from it. So what goes is
	// a policy that was only for the source, once that is taken out.
	if in.backup.bucket != "" || source != "" {
		models[keyBackupPolicy] = iamPolicy(in, keyBackupPolicy, bucketPolicy(in.backup.bucket, source))
		models[keyBackupPolicyAttachment] = rolePolicyAttachment(in, &iamv1beta1.RolePolicyAttachmentSpecForProvider{
			RoleRef: &iamv1beta1.RolePolicyAttachmentSpecForProviderRoleRef{Name: ptr.To(in.objectName(keyBackupRole))},
			// By name: a selector could find the policy of the load balancer controller.
			PolicyArnRef: &iamv1beta1.RolePolicyAttachmentSpecForProviderPolicyArnRef{Name: ptr.To(in.objectName(keyBackupPolicy))},
		})
	}
	// A restore works without a location: the source is a bucket of its own.
	messages := gate(in, models, in.backup.located || source != "", locationSet, keyBackupPolicy, keyBackupPolicyAttachment)
	messages = append(messages, gate(in, models, in.oidcProviderARN != "" && in.deployed[keyUXPRelease],
		"eks-cluster reports its ARN and its OIDC issuer and uxp-release is deployed",
		keyOIDCProvider, keyBackupRole, keyBackupPolicy, keyBackupPolicyAttachment, keyBackupServiceAccount, keyControllerRestart)...)
	resources, err := toComposedResources(in, models)
	return built{resources: resources, messages: messages}, err
}
