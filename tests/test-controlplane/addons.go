package main

const vpaRepository = "https://charts.fairwinds.com/stable"

// The features of UXP: provider autoscaling and Knative.
func addonCases() []testCase {
	vpaOn := obj{"providerVerticalPodAutoscaling": obj{
		"enabled":   "yes",
		"minCpu":    "500m",
		"maxCpu":    "2",
		"minMemory": "100Mi",
		"maxMemory": "4000Mi",
	}}
	return []testCase{
		{
			name: "with-vpa",
			xr:   xrAs(obj{"name": "test-cp-xr"}, vpaOn),
			expected: list{
				expect(releaseType, "test-cp-vpa", forProvider(obj{
					"chart":     obj{"name": "vpa", "repository": vpaRepository, "version": "4.10.1"},
					"namespace": "kube-system",
				})),
			},
		},

		{
			name:     "with-vpa-deployed",
			xr:       xr(vpaOn),
			observed: list{deployedChart("test-cp-vpa", "vpa-release", "vpa", vpaRepository, "4.10.1")},
			expected: list{
				expect(objectType, "test-cp-upbound-runtime-config", manifest(obj{
					"kind": "UpboundRuntimeConfig",
					"spec": obj{"capabilities": list{"ProviderVPA"}},
				})),
				expect(releaseType, "test-cp-uxp", uxpManagerArgs(list{"--enable-provider-vpa"})),
			},
		},

		{
			name: "vpa-and-knative-merged",
			xr: xr(obj{
				"providerVerticalPodAutoscaling": obj{"enabled": "yes"},
				"knative":                        obj{"enabled": "yes"},
			}),
			observed: list{
				deployedChart("test-cp-vpa", "vpa-release", "vpa", vpaRepository, "4.10.1"),
				deployedChart("test-cp-certmanager", "certmanager-release",
					"cert-manager", "https://charts.jetstack.io", "v1.20.3"),
				deployedChart("test-cp-knative-operator", "knative-operator-release",
					"knative-operator", "https://knative.github.io/operator", "v1.21.1"),
				observed(objectType, "test-cp-knative-serving-cr", "knative-serving-cr", obj{
					"spec": obj{"providerConfigRef": obj{"name": "test-cp"}},
					"status": obj{"atProvider": obj{"manifest": obj{"status": obj{
						"conditions": list{isReady()},
					}}}},
				}),
			},
			expected: list{
				expect(objectType, "test-cp-upbound-runtime-config", manifest(obj{
					"spec": obj{"capabilities": list{"ProviderVPA", "FunctionKnativeRuntime"}},
				})),
				expect(releaseType, "test-cp-uxp",
					uxpManagerArgs(list{"--enable-provider-vpa", "--enable-knative-runtime"})),
			},
		},

		// cert-manager is the release that is always there, not one of Knative's own.
		{
			name: "with-knative",
			xr:   xrAs(obj{"name": "test-cp-xr"}, obj{"knative": obj{"enabled": "yes"}}),
			expected: list{
				expect(releaseType, "test-cp-certmanager", forProvider(obj{
					"chart": obj{"name": "cert-manager", "repository": "https://charts.jetstack.io"},
				})),
				expect(releaseType, "test-cp-knative-operator", forProvider(obj{
					"chart": obj{"name": "knative-operator", "repository": "https://knative.github.io/operator"},
				})),
			},
		},
	}
}
