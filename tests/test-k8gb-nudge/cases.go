package main

func nudgeCases() []testCase {
	return []testCase{
		// The ConfigMap of k8gb's zone is observed, which gates readiness, and an inert nudge Service makes k8gb run its
		// CoreDNS bootstrap again while that zone is missing. Both hold the teardown of the EKS. Nothing is observed
		// yet, so the nudge is idle.
		{
			name: "with-k8gb-bootstrap-objects",
			expected: list{
				object("test-cp-k8gb-zone-delegation", "default", obj{
					"managementPolicies": list{"Observe"},
					"forProvider": obj{"manifest": obj{
						"apiVersion": "v1",
						"kind":       "ConfigMap",
						"metadata":   obj{"name": "k8gb-zone-delegation", "namespace": "k8gb"},
					}},
					"readiness":         readyOnceWritten,
					"providerConfigRef": obj{"name": "test-cp", "kind": "ProviderConfig"},
				}),
				// Never in the namespace k8gb, where k8gb takes the first Service with this label as its CoreDNS.
				// Headless, with no selector and no ports.
				object("test-cp-k8gb-bootstrap-nudge", "default", obj{
					"managementPolicies": list{"*"},
					"forProvider": obj{"manifest": obj{
						"apiVersion": "v1",
						"kind":       "Service",
						"metadata": obj{
							"name":        "k8gb-bootstrap-nudge",
							"namespace":   "default",
							"labels":      obj{"app.kubernetes.io/name": "coredns"},
							"annotations": idle,
						},
						"spec": obj{"clusterIP": "None"},
					}},
					"providerConfigRef": obj{"name": "test-cp", "kind": "ProviderConfig"},
				}),
				usage("test-cp-usage-k8gb-zone-delegation-eks", obj{
					"of": obj{"kind": "EKS", "resourceRef": obj{"name": "test-cp"}},
					"by": obj{"kind": "Object", "resourceRef": obj{"name": "test-cp-k8gb-zone-delegation"}},
				}),
				usage("test-cp-usage-k8gb-bootstrap-nudge-eks", obj{
					"of": obj{"kind": "EKS", "resourceRef": obj{"name": "test-cp"}},
					"by": obj{"kind": "Object", "resourceRef": obj{"name": "test-cp-k8gb-bootstrap-nudge"}},
				}),
				// The complete composed set (exact length). The Elastic IPs aren't allocated yet, so the k8gb release is
				// held.
				composes(withNudge),
			},
		},

		// k8gb has written its zone. This is the steady state, in which the nudge Service never changes.
		{
			name:     "k8gb-bootstrap-nudge-idle-once-zone-written",
			observed: list{coreDNSWithLoadBalancer(), observedZone(obj{"data": zoneData})},
			expected: list{object("test-cp-k8gb-bootstrap-nudge", "", annotated(idle))},
		},

		// CoreDNS has the hostname of its load balancer, but the zone's ConfigMap is still empty: k8gb gave up on a
		// hostname that didn't resolve yet. The annotation of the nudge is a time bucket, asserted to be aligned to 2m.
		{
			name:     "k8gb-bootstrap-nudge-while-zone-missing",
			observed: list{coreDNSWithLoadBalancer(), observedZone(nil)},
			expected: list{nudging(list{"*"})},
		},

		// Provision pushes updates, so like Full it nudges and gates Ready on the zone; it only never deletes.
		{
			name:     "k8gb-bootstrap-nudge-provision-nudges",
			mode:     "Provision",
			observed: list{coreDNSWithLoadBalancer(), observedZone(nil)},
			expected: list{
				nudging(list{"Observe", "Create", "Update", "LateInitialize"}),
				object("test-cp-k8gb-zone-delegation", "", obj{
					"managementPolicies": list{"Observe"},
					"readiness":          readyOnceWritten,
				}),
			},
		},

		// Deprovision pushes no Update, so it never nudges, and it must not gate Ready on the zone: a decommission has to
		// reach Ready. A nudge Object from before that still holds "nudging" would never be reset or report Available, so
		// it isn't composed, and garbage collection deletes it. The exact length of resourceRefs proves that it and its
		// Usage are absent.
		{
			name:     "k8gb-bootstrap-nudge-deprovision-composes-none",
			mode:     "Deprovision",
			observed: list{coreDNSWithLoadBalancer(), observedZone(nil), leftoverNudge()},
			expected: list{
				object("test-cp-k8gb-zone-delegation", "", obj{
					"managementPolicies": list{"Observe"},
					"readiness":          readyOnceCreated,
				}),
				// Decommissioning deletes: the Object of the CoreDNS Service waits for the load balancer to go.
				object("test-cp-k8gb-coredns", "", obj{"managementPolicies": list{"Observe", "Delete"}}),
				composes(withoutNudge()),
			},
		},

		// A nudge Object that has read its Service (e.g. the XR moved from Full to ObserveOnly) is kept, with Observe, so
		// the switch doesn't garbage-collect it and delete the Service. With Observe alone it counts as up to date, so a
		// leftover "nudging" doesn't keep the XR from Ready.
		{
			name:     "k8gb-bootstrap-nudge-observe-only-keeps-composed",
			mode:     "ObserveOnly",
			observed: list{coreDNSWithLoadBalancer(), observedZone(nil), leftoverNudge()},
			expected: list{
				object("test-cp-k8gb-bootstrap-nudge", "",
					merge(obj{"managementPolicies": list{"Observe"}}, annotated(idle))),
				usage("test-cp-usage-k8gb-bootstrap-nudge-eks", nil),
				object("test-cp-k8gb-zone-delegation", "", obj{
					"managementPolicies": list{"Observe"},
					"readiness":          readyOnceCreated,
				}),
				// ObserveOnly never deletes the CoreDNS Service.
				object("test-cp-k8gb-coredns", "", obj{"managementPolicies": list{"Observe"}}),
			},
		},

		// A nudge Object that never read its Service would, with Observe, report it missing and never be Ready, so it and
		// its Usage are dropped. Nothing was read, so garbage collection removes nothing from the cluster.
		{
			name:     "k8gb-bootstrap-nudge-observe-only-drops-unread",
			mode:     "ObserveOnly",
			observed: list{coreDNSWithLoadBalancer(), observedZone(nil), unreadNudge()},
			expected: list{composes(withoutNudge())},
		},
	}
}
