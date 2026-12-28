package main

// The smallest XR, the network and the cluster.
func basicCases() []testCase {
	return []testCase{
		// The smallest XR: what it composes, whole, with every default of the XRD. cert-manager is always installed,
		// whatever Knative and the license do.
		{
			name: "basic",
			xr: controlPlane(obj{"name": "test-cp"}, obj{
				"id":     "test-cp",
				"region": "us-east-1",
				"nodes":  obj{"count": 2},
			}),
			// The XR has no namespace, so the composed resources fall back to "default".
			expected: list{
				// No network parameter: the default is three zones, which survives the loss of one.
				obj{
					"apiVersion": networkType.apiVersion,
					"kind":       networkType.kind,
					"metadata":   identity("test-cp", "default", obj{resourceName: "network"}),
					"spec": exact(parameters(obj{
						"id":                 "test-cp",
						"region":             "us-east-1",
						"providerConfigName": "default",
						"managementPolicies": list{"*"},
						"vpcCidrBlock":       "192.168.0.0/16",
						"subnets": list{
							obj{"availabilityZone": "us-east-1a", "cidrBlock": "192.168.0.0/19", "type": "public"},
							obj{"availabilityZone": "us-east-1b", "cidrBlock": "192.168.32.0/19", "type": "public"},
							obj{"availabilityZone": "us-east-1c", "cidrBlock": "192.168.64.0/19", "type": "public"},
							obj{"availabilityZone": "us-east-1a", "cidrBlock": "192.168.96.0/19", "type": "private"},
							obj{"availabilityZone": "us-east-1b", "cidrBlock": "192.168.128.0/19", "type": "private"},
							obj{"availabilityZone": "us-east-1c", "cidrBlock": "192.168.160.0/19", "type": "private"},
						},
					})),
				},
				// No iam key: the XR names no principal.
				obj{
					"apiVersion": eksType.apiVersion,
					"kind":       eksType.kind,
					"metadata":   identity("test-cp", "default", obj{resourceName: "eks-cluster"}),
					"spec": exact(parameters(obj{
						"id":                 "test-cp",
						"region":             "us-east-1",
						"providerConfigName": "default",
						"managementPolicies": list{"*"},
						"version":            "1.34",
						"nodes":              obj{"count": 2, "instanceType": "t3.small"},
						"accessConfig": obj{
							"bootstrapClusterCreatorAdminPermissions": true,
							"authenticationMode":                      "API_AND_CONFIG_MAP",
						},
						"naming": "Generated",
					})),
				},
				// Mode Full writes the standard "*" on every managed resource.
				obj{
					"apiVersion": releaseType.apiVersion,
					"kind":       releaseType.kind,
					"metadata":   identity("test-cp-uxp", "default", obj{resourceName: "uxp-release"}),
					"spec": exact(obj{
						"managementPolicies": list{"*"},
						"providerConfigRef":  obj{"kind": "ProviderConfig", "name": "test-cp"},
						"forProvider": obj{
							"namespace": "crossplane-system",
							"chart": obj{
								"name":       "crossplane",
								"repository": "oci://xpkg.upbound.io/upbound",
								"version":    "2.2.1-up.1",
							},
							"skipCreateNamespace": false,
							"wait":                true,
							"waitTimeout":         "20m",
							"values": obj{"upbound": obj{"manager": obj{"metering": obj{"podSecurityContext": obj{
								"fsGroup":             65532,
								"fsGroupChangePolicy": "OnRootMismatch",
							}}}}},
						},
					}),
				},
				obj{
					"apiVersion": releaseType.apiVersion,
					"kind":       releaseType.kind,
					"metadata":   identity("test-cp-certmanager", "default", obj{resourceName: "certmanager-release"}),
					"spec": exact(obj{
						"managementPolicies": list{"*"},
						"providerConfigRef":  obj{"kind": "ProviderConfig", "name": "test-cp"},
						"forProvider": obj{
							"namespace": "cert-manager",
							"chart": obj{
								"name":       "cert-manager",
								"repository": "https://charts.jetstack.io",
								"version":    anyValue{},
							},
							"skipCreateNamespace": false,
							"wait":                true,
							"set":                 list{obj{"name": "crds.enabled", "value": "true"}},
						},
					}),
				},
				obj{
					"apiVersion": usageType.apiVersion,
					"kind":       usageType.kind,
					"metadata":   identity("test-cp-usage-release-eks", "default", obj{resourceName: "usage-release-eks"}),
					"spec": outlives(
						obj{"kind": "EKS", "resourceRef": obj{"name": "test-cp", "namespace": "default"}},
						side("Release", "test-cp-uxp"),
					),
				},
				obj{
					"apiVersion": usageType.apiVersion,
					"kind":       usageType.kind,
					"metadata":   identity("test-cp-usage-eks-network", "default", obj{resourceName: "usage-eks-network"}),
					"spec": outlives(
						obj{"kind": "Network", "resourceRef": obj{"name": "test-cp", "namespace": "default"}},
						side("EKS", "test-cp"),
					),
				},
				// The complete composed set. assertResources checks only what it names, so this list (exact length,
				// sorted by apiVersion, kind and name) is what catches a surplus resource. The status is complete too.
				expectXR(merge(composes(resourceRefs(smallest)), obj{"status": obj{"controlplane": exact(obj{
					"created":   "",
					"uxp":       obj{"version": "2.2.1-up.1", "ready": false},
					"resources": obj{"total": 0, "synced": 0, "ready": 0, "syncedAndReady": 0},
					"nodes":     obj{"instanceType": "t3.small"},
					"conditions": list{obj{
						"type":    "Ready",
						"status":  "False",
						"reason":  "Creating",
						"message": "Waiting for resources: 0/0 ready",
					}},
				})}})),
			},
		},

		// Custom network parameters pass straight through to the Network.
		{
			name: "network-custom-passthrough",
			xr: xr(obj{
				"region": "eu-central-1",
				"network": obj{
					"vpcCidrBlock": "10.0.0.0/16",
					"subnets": list{
						obj{"availabilityZone": "eu-central-1a", "type": "public", "cidrBlock": "10.0.0.0/20"},
						obj{"availabilityZone": "eu-central-1b", "type": "private", "cidrBlock": "10.0.16.0/20"},
					},
				},
			}),
			expected: list{
				expect(networkType, "test-cp", parameters(obj{
					"vpcCidrBlock": "10.0.0.0/16",
					"subnets": list{
						obj{"availabilityZone": "eu-central-1a", "type": "public", "cidrBlock": "10.0.0.0/20"},
						obj{"availabilityZone": "eu-central-1b", "type": "private", "cidrBlock": "10.0.16.0/20"},
					},
				})),
			},
		},

		// The running node group's instance type (t3.large) differs from the desired t3.small. It is read from the
		// composed EKS's status.eks.nodeGroup and drives the condition NodeGroupTypeImmutable in the XR's status. The
		// composition renders normally while it reports the drift; the EKS still gets the desired instance type.
		{
			name: "node-type-drift",
			xr: xr(obj{
				// "no" is the default of each.
				"backup":                         obj{},
				"providerVerticalPodAutoscaling": obj{},
				"knative":                        obj{},
				"k8gb":                           obj{},
				"argocd":                         obj{},
			}),
			observed: list{observedCluster(obj{"nodeGroup": obj{"instanceType": "t3.large"}})},
			expected: list{
				expect(eksType, "test-cp", parameters(obj{"nodes": obj{"count": 2, "instanceType": "t3.small"}})),
				expectXR(merge(composes(resourceRefs(smallest)), obj{"status": obj{"controlplane": exact(obj{
					"created":                        "",
					"uxp":                            obj{"version": "2.2.1-up.1", "ready": false},
					"resources":                      obj{"total": 1, "synced": 0, "ready": 0, "syncedAndReady": 0},
					"nodes":                          obj{"instanceType": "t3.small", "currentInstanceType": "t3.large"},
					"providerVerticalPodAutoscaling": obj{"enabled": "no"},
					"knative":                        obj{"enabled": "no"},
					"k8gb":                           obj{"enabled": "no"},
					"conditions": list{
						obj{
							"type":    "Ready",
							"status":  "False",
							"reason":  "Creating",
							"message": "Waiting for resources: 0/1 ready",
						},
						obj{
							"type":   "NodeGroupTypeImmutable",
							"status": "True",
							"reason": "ImmutableField",
							"message": "NodeGroup instanceType is immutable. Current: t3.large, Desired: t3.small. " +
								"To change instance type, provision a new ControlPlane with backup.installFrom " +
								"pointing to this control plane's backup.",
						},
					},
				})}})),
			},
		},
	}
}
