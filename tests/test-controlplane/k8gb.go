package main

func k8gbCases() []testCase {
	const nsName = "gslb-ns-aws-us-east-1-test-cp-gslb.example.com"
	return []testCase{
		{
			name:     "with-k8gb",
			xr:       xr(obj{"k8gb": k8gbOn}),
			observed: allocatedEIPs(),
			expected: list{
				expect(eipType, "test-cp-k8gb-eip-0", forProvider(obj{"domain": "vpc", "region": "us-east-1"})),
				merge(expectImported(releaseType, "test-cp-k8gb", "k8gb"), obj{"spec": obj{
					"rollbackLimit": 3,
					"forProvider": obj{
						"chart":     obj{"name": "k8gb", "repository": "https://www.k8gb.io", "version": "v0.20.0"},
						"namespace": "k8gb",
						// Helm's wait would block on CoreDNS until k8gb has written its zone.
						"wait":                               false,
						"(contains(keys(@), 'waitTimeout'))": false,
						"values": obj{
							"k8gb": obj{
								"clusterGeoTag": "aws-us-east-1-test-cp",
								"dnsZones": list{
									obj{"loadBalancedZone": "gslb.example.com", "parentZone": "example.com"},
								},
							},
							"extdns": obj{"enabled": false},
							"coredns": obj{
								"serviceType": "LoadBalancer",
								// TCP and UDP port 53 on one listener, and cross-zone, so that queries over TCP and to
								// the Elastic IP of a zone without a node are answered.
								"service": obj{"annotations": obj{
									"service.beta.kubernetes.io/aws-load-balancer-eip-allocations":         "eipalloc-000,eipalloc-001,eipalloc-002",
									"service.beta.kubernetes.io/aws-load-balancer-enable-tcp-udp-listener": "true",
									"service.beta.kubernetes.io/aws-load-balancer-attributes":              "load_balancing.cross_zone.enabled=true",
								}},
							},
						},
					},
				}}),
				// What holds the teardown until the CoreDNS Service is gone. It only observes, but deleting it waits
				// until the load balancer controller has removed the load balancer.
				expect(objectType, "test-cp-k8gb-coredns", merge(
					policies(list{"Observe", "Delete"}),
					manifest(obj{"kind": "Service", "metadata": obj{"name": "k8gb-coredns", "namespace": "k8gb"}}),
				)),
				exists(usageType, "test-cp-usage-k8gb-eks"),
				exists(usageType, "test-cp-usage-k8gb-coredns-eks"),
				expect(usageType, "test-cp-usage-k8gb-eip-0-release",
					obj{"of": side("EIP", "test-cp-k8gb-eip-0"), "by": side("Release", "test-cp-k8gb")}),
				exists(usageType, "test-cp-usage-k8gb-eip-2-release"),
				expect(usageType, "test-cp-usage-lbcontroller-k8gb",
					obj{"of": side("Release", "test-cp-lb-controller"), "by": side("Release", "test-cp-k8gb")}),
				// The k8gb release doesn't wait when it is uninstalled, so the Object of the CoreDNS Service holds the
				// load balancer controller and the Elastic IPs until the load balancer is gone.
				expect(usageType, "test-cp-usage-lbcontroller-k8gb-coredns", outlives(
					merge(obj{"apiVersion": releaseType.apiVersion}, side("Release", "test-cp-lb-controller")),
					merge(obj{"apiVersion": objectType.apiVersion}, side("Object", "test-cp-k8gb-coredns")),
				)),
				expect(usageType, "test-cp-usage-k8gb-eip-0-coredns", outlives(
					merge(obj{"apiVersion": eipType.apiVersion}, side("EIP", "test-cp-k8gb-eip-0")),
					side("Object", "test-cp-k8gb-coredns"),
				)),
				exists(usageType, "test-cp-usage-k8gb-eip-2-coredns"),
			},
		},

		// Provision never deletes what it provisioned: the Object of the CoreDNS Service only observes, so deleting the
		// XR leaves the Service and its load balancer alone.
		{
			name:     "k8gb-coredns-gate-provision-never-deletes",
			xr:       xr(obj{"managementMode": "Provision", "k8gb": k8gbOn}),
			expected: list{expect(objectType, "test-cp-k8gb-coredns", policies(list{"Observe"}))},
		},

		// k8gb's peers in this cloud, on the same dnsZone, are found among all ControlPlanes. A peer's geo tag comes
		// from its id, not from its XR's name, and the XR is never its own peer.
		{
			name: "k8gb-ext-geo-tags-from-peer-ids",
			xr:   xrAs(obj{"name": "test-cp-xr"}, obj{"k8gb": k8gbOn}),
			extra: list{
				k8gbPeer("test-cp-xr", "test-cp", "us-east-1", "gslb.example.com"),
				k8gbPeer("peer-xr", "peer-cp", "us-west-2", "gslb.example.com"),
				k8gbPeer("other-zone-xr", "other-zone-cp", "us-west-2", "other.example.com"),
			},
			observed: allocatedEIPs(),
			expected: list{
				expect(releaseType, "test-cp-k8gb", forProvider(obj{"values": obj{"k8gb": obj{
					"clusterGeoTag":          "aws-us-east-1-test-cp",
					"extGslbClustersGeoTags": "aws-us-west-2-peer-cp",
				}}})),
			},
		},

		// Three Elastic IPs are wanted and none is allocated: K8gbInstall is WaitingForEIPs.
		{
			name: "with-k8gb-eips-pending",
			xr:   xr(obj{"k8gb": k8gbOn}),
			expected: list{
				// Identity tags: the key that an import looks for, and the logical name of the resource.
				expect(eipType, "test-cp-k8gb-eip-0", forProvider(obj{
					"region": "us-east-1",
					"tags":   identityTags("test-cp", "k8gb-eip-0"),
				})),
				exists(eipType, "test-cp-k8gb-eip-2"),
				expectXR(conditions(obj{"type": "Ready"}, obj{
					"type":   "K8gbInstall",
					"status": "False",
					"reason": "WaitingForEIPs",
					"message": "Waiting for CoreDNS Elastic IPs: 0/3 allocated. k8gb install is held until all " +
						"are ready.",
				})),
			},
		},

		// No public subnet, so no Elastic IP: K8gbInstall is NoPublicSubnet.
		{
			name: "with-k8gb-no-public-subnet",
			xr: xr(obj{
				"network": obj{"subnets": list{
					obj{"availabilityZone": "us-east-1a", "cidrBlock": "192.168.96.0/19", "type": "private"},
				}},
				"k8gb": k8gbOn,
			}),
			expected: list{
				expectXR(conditions(obj{"type": "Ready"}, obj{
					"type":   "K8gbInstall",
					"status": "False",
					"reason": "NoPublicSubnet",
					"message": "k8gb is enabled but the network has no public subnet, so the CoreDNS NLB and k8gb " +
						"cannot be provisioned. Provide at least one public subnet.",
				})),
			},
		},

		// The Object of the CoreDNS Service reports the load balancer's endpoint, and the XR has the k8gb status that
		// a DNS delegation is made from.
		{
			name: "with-k8gb-endpoint",
			xr:   xr(obj{"k8gb": k8gbOn}),
			observed: append(list{
				observed(objectType, "test-cp-k8gb-coredns", "k8gb-coredns-observe", obj{
					"status": obj{"atProvider": obj{"manifest": obj{"status": obj{"loadBalancer": obj{"ingress": list{
						obj{"hostname": "k8gb-nlb-abc123.elb.us-east-1.amazonaws.com"},
					}}}}}},
				}),
			}, allocatedEIPs()...),
			expected: list{
				expectXR(status(obj{"k8gb": obj{
					"enabled":         "yes",
					"coreDNSEndpoint": "k8gb-nlb-abc123.elb.us-east-1.amazonaws.com",
					"nsName":          nsName,
					"glueAddresses":   list{"52.0.0.1", "52.0.0.2", "52.0.0.3"},
					"delegationRecord": "gslb.example.com. NS " + nsName + ".\n" +
						nsName + ". A 52.0.0.1\n" +
						nsName + ". A 52.0.0.2\n" +
						nsName + ". A 52.0.0.3",
				}})),
			},
		},
	}
}

// k8gbPeer is a ControlPlane with k8gb on, as the function finds it among all ControlPlanes.
func k8gbPeer(name, id, region, dnsZone string) obj {
	return controlPlane(obj{"name": name, "namespace": "default"}, obj{
		"id":     id,
		"region": region,
		"k8gb":   obj{"enabled": "yes", "dnsZone": dnsZone},
	})
}
