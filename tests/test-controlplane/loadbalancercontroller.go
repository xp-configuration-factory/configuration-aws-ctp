package main

// The AWS Load Balancer Controller, which k8gb and Argo CD bring in, and its access to AWS.
func loadBalancerControllerCases() []testCase {
	return []testCase{
		// Before the cluster's name is known, only the IAM role, its policy and the Usages render; the Pod Identity
		// association and the release wait for status.eks. Envoy Gateway comes in with k8gb too.
		{
			name: "k8gb-lbcontroller-iam",
			xr:   xr(obj{"k8gb": k8gbOn}),
			expected: list{
				// The identity tags make this role importable; without them a bootstrap without state creates a second
				// one. IAM is global, so the render has no region here.
				expect(roleType, "test-cp-lb-controller",
					forProvider(obj{"tags": identityTags("test-cp", "lb-controller-role")})),
				expect(policyType, "test-cp-lb-controller",
					forProvider(obj{"tags": identityTags("test-cp", "lb-controller-policy")})),
				exists(releaseType, "test-cp-envoy-gateway"),
				expect(usageType, "test-cp-usage-lbcontroller-eks",
					obj{"of": obj{"kind": "EKS"}, "by": obj{"kind": "Release"}}),
			},
		},

		// The cluster's name and account come from status.eks.clusterArn, the VPC's id from the Network's status, so
		// that the controller doesn't look for it in the instance metadata. The Pod Identity association is Ready, so
		// the controller scales to 2 replicas.
		{
			name: "k8gb-lbcontroller-podidentity",
			xr:   xr(obj{"k8gb": k8gbOn}),
			observed: list{
				observedCluster(obj{"clusterArn": "arn:aws:eks:us-east-1:123456789012:cluster/test-cp-abc12345"}),
				observed(networkType, "test-cp", "network", obj{"status": obj{"vpcId": "vpc-0abc123"}}),
				observed(podIdentityType, "test-cp-lb-controller-pia", "lb-controller-pia",
					obj{"status": obj{"conditions": list{isReady()}}}),
			},
			expected: list{
				// A PodIdentityAssociation takes tags, so it has the identity tags like the other AWS resources.
				expect(podIdentityType, "test-cp-lb-controller-pia", forProvider(obj{
					"clusterName":    "test-cp-abc12345",
					"namespace":      "kube-system",
					"serviceAccount": "aws-load-balancer-controller",
					"roleArn":        "arn:aws:iam::123456789012:role/test-cp-lb-controller",
					"tags":           identityTags("test-cp", "lb-controller-pia"),
				})),
				// Chart 1.17.1 is controller v2.17.1; TCP_UDP listeners need v2.13 or newer.
				expect(releaseType, "test-cp-lb-controller", forProvider(obj{
					"chart": obj{
						"name":       "aws-load-balancer-controller",
						"repository": "https://aws.github.io/eks-charts",
						"version":    "1.17.1",
					},
					"namespace": "kube-system",
					"values": obj{
						"clusterName":                 "test-cp-abc12345",
						"vpcId":                       "vpc-0abc123",
						"enableServiceMutatorWebhook": false,
						"replicaCount":                2,
					},
				})),
				// The controller keeps its Pod Identity and its IAM permissions until it is uninstalled, so it can
				// still delete its load balancers and security groups.
				expect(usageType, "test-cp-usage-lb-controller-pia-release", outlives(
					side("PodIdentityAssociation", "test-cp-lb-controller-pia"), side("Release", "test-cp-lb-controller"))),
				expect(usageType, "test-cp-usage-lb-controller-attach-release", outlives(
					side("RolePolicyAttachment", "test-cp-lb-controller-attach"), side("Release", "test-cp-lb-controller"))),
				expect(usageType, "test-cp-usage-lb-controller-role-release", outlives(
					side("Role", "test-cp-lb-controller"), side("Release", "test-cp-lb-controller"))),
				expect(usageType, "test-cp-usage-lb-controller-policy-release", outlives(
					side("Policy", "test-cp-lb-controller"), side("Release", "test-cp-lb-controller"))),
			},
		},
	}
}
