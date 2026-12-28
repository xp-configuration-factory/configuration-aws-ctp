package main

// The external names of what an earlier control plane left in AWS.
//
// The import Composition queries AWS and leaves the results in the context, under "import". These cases put them there
// and render the default Composition on purpose: the function reads the context whichever Composition runs it, so this is
// the same code. apis/ctp/composition-import.yaml isn't rendered here: its function-aws-query steps return a fatal result
// unless the calls to AWS succeed, which needs credentials (functionCredentialsPath) and an endpoint that answers them
// (AWS_ENDPOINT_URL pointed at moto).

const (
	ec2ARN = "arn:aws:ec2:us-east-1:123456789012:"

	// A subnet by its zone, CIDR block and type, which is also how its route table association is named.
	privateSubnet = "us-east-1a-192-168-96-0-19-private"
)

// found is the context with what the queries found.
func found(results obj) obj { return obj{"import": results} }

// tagged is a hit of the Tagging API: a resource with the identity tags of the ControlPlane id.
func tagged(arn, id, resource string) obj { return obj{"arn": arn, "tags": identityTags(id, resource)} }

// liveSubnet is a subnet that EC2 describes, which are only those that exist.
func liveSubnet(subnetID, id, resource string) obj {
	return obj{"subnetId": subnetID, "state": "available", "tags": identityTags(id, resource)}
}

// provisionXR is what a control plane is built again with: mode Provision.
func provisionXR(params obj) obj { return xr(merge(obj{"managementMode": "Provision"}, params)) }

// handedOn expects external names among the parameters of the Network or the EKS, which compose the resources.
func handedOn(t resourceType, names obj) obj {
	return expect(t, "test-cp", parameters(obj{"externalNames": names}))
}

// observedBare is observed without a namespace, which the XR doesn't have either.
func observedBare(t resourceType, name string, annotations, fields obj) obj {
	return observedAs(t, obj{"name": name, "annotations": annotations}, fields)
}

func importCases() []testCase {
	return []testCase{
		// A tagged Elastic IP in the context gives the composed EIP its external name, so Crossplane observes the
		// existing address instead of allocating a second one.
		{
			name: "import-injects-eip-external-name",
			context: found(obj{"tagged": list{
				tagged(ec2ARN+"elastic-ip/eipalloc-0abc", "test-cp", "k8gb-eip-0"),
			}}),
			xr:       provisionXR(obj{"k8gb": k8gbOn}),
			expected: list{expectImported(eipType, "test-cp-k8gb-eip-0", "eipalloc-0abc")},
		},

		// Some identifiers need no query: the id of the OIDC provider is its ARN, and a role policy attachment is
		// imported as role-name/policy-arn. Both are made of values that the function already has.
		//
		// The import has empty results, which isolates these names: they are derived only when there is an import, and
		// nothing is found by its tags. Without one the default Composition injects nothing, and this renders like any
		// other control plane.
		{
			name:    "import-derives-oidc-and-attachment",
			context: found(obj{"tagged": list{}}),
			xr:      provisionXR(obj{"backup": backupOn}),
			observed: list{
				observedBare(eksType, "test-cp", obj{resourceName: "eks-cluster"}, obj{"status": obj{"eks": obj{
					"clusterArn":    "arn:aws:eks:us-east-1:123456789012:cluster/test-cp-abc12345",
					"oidcIssuerUrl": "https://oidc.eks.us-east-1.amazonaws.com/id/ABC123XYZ",
				}}}),
				observedBare(releaseType, "test-cp-uxp", obj{resourceName: "uxp-release"}, obj{"status": deployed}),
			},
			expected: list{
				merge(
					expectImported(oidcProviderType, "test-cp-oidc",
						"arn:aws:iam::123456789012:oidc-provider/oidc.eks.us-east-1.amazonaws.com/id/ABC123XYZ"),
					obj{"spec": forProvider(obj{"tags": identityTags("test-cp", "oidc-provider")})},
				),
				// The role and the policy have their identity tags for the same reason: an import finds them by these.
				expect(roleType, "test-cp-backup-irsa",
					forProvider(obj{"tags": identityTags("test-cp", "backup-irsa-role")})),
				expect(policyType, "test-cp-backup-s3",
					forProvider(obj{"tags": identityTags("test-cp", "backup-s3-policy")})),
				expectImported(roleAttachmentType, "test-cp-backup-attach",
					"test-cp-backup-irsa/arn:aws:iam::123456789012:policy/test-cp-backup-s3"),
			},
		},

		// The Pod Identity association has to be scoped to THIS cluster on the first reconcile, before the EKS reports
		// status.eks.clusterArn. No EKS is observed here, so the cluster's name is known only if it is derived from the
		// id and Deterministic naming. Without that the two candidates are ambiguous, no external name is injected, and
		// the association is created, which conflicts (409) with the live one and never recovers.
		{
			name: "import-scopes-pia-by-derived-cluster-name-before-eks-status",
			context: found(obj{"tagged": list{
				tagged("arn:aws:eks:us-east-1:123456789012:podidentityassociation/test-cp-old-eks/a-staleaaaaaaaaaaa",
					"test-cp", "ebsCSIDriverPodIdentityAssociation"),
				tagged("arn:aws:eks:us-east-1:123456789012:podidentityassociation/test-cp-eks/a-livebbbbbbbbbbbb",
					"test-cp", "ebsCSIDriverPodIdentityAssociation"),
			}}),
			xr:       provisionXR(obj{"naming": "Deterministic"}),
			expected: list{handedOn(eksType, obj{"ebsCSIDriverPodIdentityAssociation": "a-livebbbbbbbbbbbb"})},
		},

		// The two SecurityGroupRules for databases have a crc32 hash that Terraform computes as their external name.
		// No API of AWS has it, so the import derives it from the id of the security group that was found by its tags.
		// It is asserted on the Network, because configuration-aws-network composes those rules, not this repository.
		{
			name: "import-derives-security-group-rule-hash",
			context: found(obj{"tagged": list{
				tagged("arn:aws:ec2:us-east-1:609897127049:security-group/sg-0ecce795575a1aef7", "test-cp", "sg"),
			}}),
			xr: provisionXR(nil),
			expected: list{handedOn(networkType, obj{
				"sg": "sg-0ecce795575a1aef7",
				// Observed on real AWS for this exact signature of a rule, not generated by this code.
				"sgr-postgres": "sgrule-2141789600",
			})},
		},

		// What describing the subnets is for: the Tagging API returns deleted subnets under the same tags as live ones,
		// so its hits have to be refused as ambiguous. The describe lists only live subnets, and wins.
		//
		// The other control plane's entry has the SAME logical name under a different ctp-id, which makes this prove the
		// check of the identity: without it there are two candidates, the describe refuses them as well, and the
		// asserted key is absent rather than wrong.
		{
			name: "import-resolves-ambiguous-subnet-from-live-describe",
			context: found(obj{
				"tagged": list{
					tagged(ec2ARN+"subnet/subnet-0aa11bb22cc33dd44", "test-cp", "subnet-"+privateSubnet),
					tagged(ec2ARN+"subnet/subnet-0ee55ff66aa77bb88", "test-cp", "subnet-"+privateSubnet),
				},
				"subnets": list{
					liveSubnet("subnet-0aa11bb22cc33dd44", "test-cp", "subnet-"+privateSubnet),
					liveSubnet("subnet-0ff99ee88dd77cc66", "other-cp", "subnet-"+privateSubnet),
				},
				"routeTables": list{},
			}),
			xr:       provisionXR(nil),
			expected: list{handedOn(networkType, obj{"subnet-" + privateSubnet: "subnet-0aa11bb22cc33dd44"})},
		},

		// Associations have no tags, so they are matched through their subnet: the Network derives subnet-<suffix> and
		// rta-<suffix> from one entry of subnets.
		//
		// rtbassoc-0112233445566778 is the main association, which is never imported. This case does NOT prove that:
		// assertResources matches a subset and can't see a surplus key. rtbassoc-0999888777666555 is disassociated and
		// comes after the live one, so it has to be skipped for its state, or it overwrites the asserted value.
		{
			name: "import-derives-route-table-associations",
			context: found(obj{
				"tagged":  list{},
				"subnets": list{liveSubnet("subnet-0aa11bb22cc33dd44", "test-cp", "subnet-"+privateSubnet)},
				"routeTables": list{obj{
					"routeTableId": "rtb-0abc11223344556677",
					"vpcId":        "vpc-0abc11223344556677",
					"tags":         identityTags("test-cp", "rt"),
					"associations": list{
						obj{
							"routeTableAssociationId": "rtbassoc-0112233445566778",
							"routeTableId":            "rtb-0abc11223344556677",
							"subnetId":                "",
							"main":                    true,
							"state":                   "associated",
						},
						obj{
							"routeTableAssociationId": "rtbassoc-0aabbccddeeff001",
							"routeTableId":            "rtb-0abc11223344556677",
							"subnetId":                "subnet-0aa11bb22cc33dd44",
							"main":                    false,
							"state":                   "associated",
						},
						obj{
							"routeTableAssociationId": "rtbassoc-0999888777666555",
							"routeTableId":            "rtb-0abc11223344556677",
							"subnetId":                "subnet-0aa11bb22cc33dd44",
							"main":                    false,
							"state":                   "disassociated",
						},
					},
				}},
			}),
			xr: provisionXR(nil),
			expected: list{handedOn(networkType, obj{
				"subnet-" + privateSubnet: "subnet-0aa11bb22cc33dd44",
				"rta-" + privateSubnet:    "rtbassoc-0aabbccddeeff001",
			})},
		},

		// Pins the hash to the UNSIGNED crc32. Upstream's code reads as though it wraps to a signed int, which makes
		// that an easy wrong fix. Both values below come from live resources and are ABOVE 2^31, where wrapping would
		// give 992159452 and 1902502648. The value in the case above is below that boundary and can't tell the two
		// apart: keep one on each side.
		{
			name: "import-sg-rule-hash-is-unsigned-crc32",
			context: found(obj{
				"tagged": list{
					tagged("arn:aws:ec2:eu-central-1:609897127049:security-group/sg-0e6804c3dc226be29", "test-cp", "sg"),
				},
				"subnets":     list{},
				"routeTables": list{},
			}),
			xr: provisionXR(obj{"region": "eu-central-1"}),
			expected: list{handedOn(networkType, obj{
				"sgr-postgres": "sgrule-3302807844",
				"sgr-mysql":    "sgrule-2392464648",
			})},
		},

		// What the Tagging API found is checked against upbound.io/ctp-id here too, not only by the filter of the query:
		// GetResources has no guard against an empty filter, so with a filtersRef that isn't resolved it reads the whole
		// region, and this check is the only boundary left.
		//
		// Both entries have the logical name "vpc" and differ only in their ctp-id, so that this case can tell: with the
		// check the other one is dropped and the asserted value is unambiguous; without it both are candidates, they are
		// refused as ambiguous, and the asserted key is absent.
		{
			name: "import-refuses-foreign-ctp-id-in-tag-sweep",
			context: found(obj{
				"tagged": list{
					tagged(ec2ARN+"vpc/vpc-0mine11223344556", "test-cp", "vpc"),
					tagged(ec2ARN+"vpc/vpc-0other99887766554", "other-cp", "vpc"),
				},
				"subnets":     list{},
				"routeTables": list{},
			}),
			xr:       provisionXR(nil),
			expected: list{handedOn(networkType, obj{"vpc": "vpc-0mine11223344556"})},
		},

		// upbound.io/ctp-resource is an ordinary AWS tag, and its VALUE picks the resource that an identifier lands on,
		// so a name that was found is checked against what this configuration can compose. Here a live subnet is wrongly
		// tagged ctp-resource: vpc. A describe wins over the Tagging API, so without the check the subnet's id would
		// overwrite the real VPC's, and a duplicate VPC would be created. Asserting the right value catches that.
		{
			name: "import-ignores-mistagged-subnet-claiming-another-resource",
			context: found(obj{
				"tagged": list{tagged(ec2ARN+"vpc/vpc-0mine11223344556", "test-cp", "vpc")},
				"subnets": list{merge(liveSubnet("subnet-0mistagged1234", "test-cp", "vpc"), obj{
					"availabilityZone": "us-east-1a",
					"cidrBlock":        "192.168.96.0/19",
				})},
				"routeTables": list{},
			}),
			xr:       provisionXR(nil),
			expected: list{handedOn(networkType, obj{"vpc": "vpc-0mine11223344556"})},
		},

		// The route table comes only from the live describe, and it matters twice: "route" is derived from whatever "rt"
		// ends up being. The Tagging API also offers the dead rtb-0dead11223344556. The function takes no "rt" from
		// there, and if it ever did, the live one would still have to win. Asserting the live id for both keys pins
		// that: without the describe both are absent.
		//
		// "route" has to be {route-table-id}_{destination}, the id that upjet computes for an aws_route. Any other form
		// (Terraform's r-<rt><hashcode>) is rewritten on every reconcile.
		{
			name: "import-overlays-live-route-table-over-stale-tag-sweep",
			context: found(obj{
				"tagged":  list{tagged(ec2ARN+"route-table/rtb-0dead11223344556", "test-cp", "rt")},
				"subnets": list{},
				"routeTables": list{obj{
					"routeTableId": "rtb-0live99887766554",
					"tags":         identityTags("test-cp", "rt"),
					"associations": list{},
				}},
			}),
			xr: provisionXR(nil),
			expected: list{handedOn(networkType, obj{
				"rt":    "rtb-0live99887766554",
				"route": "rtb-0live99887766554_0.0.0.0/0",
			})},
		},

		// The type in the ARN is checked against the logical name. A subnet tagged ctp-resource: vpc would otherwise be
		// a second candidate for "vpc", and the ambiguity would leave the real VPC unimported.
		{
			name: "import-tag-sweep-checks-arn-type",
			context: found(obj{"tagged": list{
				tagged(ec2ARN+"vpc/vpc-0mine11223344556", "test-cp", "vpc"),
				tagged(ec2ARN+"subnet/subnet-0evil11223344556", "test-cp", "vpc"),
			}}),
			xr:       provisionXR(nil),
			expected: list{handedOn(networkType, obj{"vpc": "vpc-0mine11223344556"})},
		},

		// VPCs and gateways have no describe of their own, and the Tagging API keeps deleted ones under the live tags.
		// The live route table vouches for both, with its vpcId and the gateway of its 0.0.0.0/0, so the dead ones are
		// dropped. Without that both keys are ambiguous and absent.
		{
			name: "import-narrows-vpc-and-igw-to-live-route-table",
			context: found(obj{
				"tagged": list{
					tagged(ec2ARN+"vpc/vpc-0dead11223344556", "test-cp", "vpc"),
					tagged(ec2ARN+"vpc/vpc-0live99887766554", "test-cp", "vpc"),
					tagged(ec2ARN+"internet-gateway/igw-0dead11223344556", "test-cp", "igw"),
					tagged(ec2ARN+"internet-gateway/igw-0live99887766554", "test-cp", "igw"),
				},
				"subnets": list{},
				"routeTables": list{obj{
					"routeTableId": "rtb-0live99887766554",
					"vpcId":        "vpc-0live99887766554",
					"tags":         identityTags("test-cp", "rt"),
					"associations": list{},
					"routes": list{obj{
						"destinationCidrBlock": "0.0.0.0/0",
						"gatewayId":            "igw-0live99887766554",
						"state":                "active",
					}},
				}},
			}),
			xr:       provisionXR(nil),
			expected: list{handedOn(networkType, obj{"vpc": "vpc-0live99887766554", "igw": "igw-0live99887766554"})},
		},

		// Injected external names are carried on. Crossplane applies composed resources with server-side apply, and
		// upjet writes the annotation back only when it changes, so a reconcile that leaves it out deletes it. There is
		// no import at all here, as when the XR is switched back to the default Composition, and the observed values
		// survive: on the resource, and in the externalNames of the Network and the EKS.
		{
			name: "import-carries-forward-observed-external-names",
			xr:   provisionXR(obj{"k8gb": k8gbOn}),
			observed: list{
				observedBare(eipType, "test-cp-k8gb-eip-0",
					obj{resourceName: "k8gb-eip-0", externalName: "eipalloc-0kept"}, nil),
				observedBare(networkType, "test-cp", obj{resourceName: "network"},
					obj{"spec": parameters(obj{"externalNames": obj{"vpc": "vpc-0kept11223344556"}})}),
				observedBare(eksType, "test-cp", obj{resourceName: "eks-cluster"},
					obj{"spec": parameters(obj{"externalNames": obj{
						"ebsCSIDriverPodIdentityAssociation": "a-kept0000000000000",
					}})}),
			},
			expected: list{
				expectImported(eipType, "test-cp-k8gb-eip-0", "eipalloc-0kept"),
				handedOn(networkType, obj{"vpc": "vpc-0kept11223344556"}),
				handedOn(eksType, obj{"ebsCSIDriverPodIdentityAssociation": "a-kept0000000000000"}),
			},
		},

		// The observed external name wins over another one that was found. Taking the one that was found would point the
		// managed resource at another AWS resource, and orphan the one that it manages.
		{
			name: "import-observed-external-name-wins-over-discovery",
			context: found(obj{"tagged": list{
				tagged(ec2ARN+"elastic-ip/eipalloc-0new", "test-cp", "k8gb-eip-0"),
			}}),
			xr: provisionXR(obj{"k8gb": k8gbOn}),
			observed: list{
				observedBare(eipType, "test-cp-k8gb-eip-0",
					obj{resourceName: "k8gb-eip-0", externalName: "eipalloc-0old"}, nil),
			},
			expected: list{expectImported(eipType, "test-cp-k8gb-eip-0", "eipalloc-0old")},
		},

		// The role policy attachment of the load balancer controller is derived like the backup's: role-name/policy-arn,
		// both deterministic. Without it the attachment is imported only through Create.
		{
			name:    "import-derives-lb-controller-attachment",
			context: found(obj{"tagged": list{}}),
			xr:      provisionXR(obj{"k8gb": k8gbOn}),
			observed: list{
				observedBare(eksType, "test-cp", obj{resourceName: "eks-cluster"}, obj{"status": obj{"eks": obj{
					"clusterArn": "arn:aws:eks:us-east-1:123456789012:cluster/test-cp-eks",
				}}}),
				observedBare(networkType, "test-cp", obj{resourceName: "network"},
					obj{"status": obj{"vpcId": "vpc-0abc123"}}),
			},
			expected: list{
				expectImported(roleAttachmentType, "test-cp-lb-controller-attach",
					"test-cp-lb-controller/arn:aws:iam::123456789012:policy/test-cp-lb-controller"),
			},
		},
	}
}
