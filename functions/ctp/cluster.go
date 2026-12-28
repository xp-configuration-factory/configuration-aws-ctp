package main

import (
	"k8s.io/utils/ptr"

	"github.com/crossplane/function-sdk-go/errors"
	"github.com/crossplane/function-sdk-go/resource"

	awsv1alpha1 "dev.upbound.io/models/io/upbound/platform/aws/v1alpha1"
)

// cluster is the EKS cluster, with the ProviderConfigs for what is installed in
// it.
type cluster struct{ noValidate }

func (cluster) Build(in *input) (built, error) {
	parameters := &awsv1alpha1.EKSSpecParameters{
		ID:                 ptr.To(in.id),
		Region:             ptr.To(in.region),
		ProviderConfigName: ptr.To(in.providerConfigName),
		Version:            ptr.To(awsv1alpha1.EKSSpecParametersVersion(in.kubernetesVersion)),
		ManagementPolicies: policyItems[awsv1alpha1.EKSSpecParametersManagementPoliciesItem](in.managementPolicies()),
		// Deterministic names the cluster, its node group and the IAM roles after
		// the id. Their name is their identifier in AWS, so they are found again
		// without a query.
		Naming: ptr.To(awsv1alpha1.EKSSpecParametersNaming(in.naming)),
	}
	if err := convertViaJSON(&parameters.Nodes, in.nodes); err != nil {
		return built{}, errors.Wrap(err, "cannot convert nodes")
	}
	if err := convertViaJSON(&parameters.AccessConfig, in.accessConfig); err != nil {
		return built{}, errors.Wrap(err, "cannot convert access configuration")
	}
	if in.principalArn != nil {
		parameters.Iam = &awsv1alpha1.EKSSpecParametersIam{PrincipalArn: in.principalArn}
	}
	if names := in.clusterExternalNames(); len(names) > 0 {
		parameters.ExternalNames = &names
	}
	resources, err := toComposedResources(in, map[resource.Name]any{
		keyCluster: &awsv1alpha1.EKS{Spec: &awsv1alpha1.EKSSpec{Parameters: parameters}},
	})
	return built{
		resources: resources,
		edges: []usageEdge{{
			Key: "usage-eks-network", Of: keyNetwork, By: keyCluster,
			Reason: "EKS cluster must be fully deleted before VPC/subnets are removed",
		}},
	}, err
}
