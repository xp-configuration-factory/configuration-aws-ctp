package main

import (
	"k8s.io/utils/ptr"

	"github.com/crossplane/function-sdk-go/resource"

	iamv1beta1 "dev.upbound.io/models/io/upbound/m/aws/iam/v1beta1"
)

func iamRole(in *input, key resource.Name, trustPolicy string) *iamv1beta1.Role {
	return &iamv1beta1.Role{
		Spec: &iamv1beta1.RoleSpec{
			ProviderConfigRef: awsProviderConfig[iamv1beta1.RoleSpecProviderConfigRef](in),
			ForProvider: &iamv1beta1.RoleSpecForProvider{
				AssumeRolePolicy: ptr.To(trustPolicy),
				Tags:             identityTags(in, key),
			},
		},
	}
}

func iamPolicy(in *input, key resource.Name, document string) *iamv1beta1.Policy {
	return &iamv1beta1.Policy{
		Spec: &iamv1beta1.PolicySpec{
			ProviderConfigRef: awsProviderConfig[iamv1beta1.PolicySpecProviderConfigRef](in),
			ForProvider: &iamv1beta1.PolicySpecForProvider{
				Policy: ptr.To(document),
				Tags:   identityTags(in, key),
			},
		},
	}
}

func rolePolicyAttachment(in *input, forProvider *iamv1beta1.RolePolicyAttachmentSpecForProvider) *iamv1beta1.RolePolicyAttachment {
	return &iamv1beta1.RolePolicyAttachment{
		Spec: &iamv1beta1.RolePolicyAttachmentSpec{
			ProviderConfigRef: awsProviderConfig[iamv1beta1.RolePolicyAttachmentSpecProviderConfigRef](in),
			ForProvider:       forProvider,
		},
	}
}
