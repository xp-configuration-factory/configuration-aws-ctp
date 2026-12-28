package main

// Argo CD, and Envoy Gateway in front of it.
func argoCDCases() []testCase {
	envoyGatewayDeployed := deployedRelease("test-cp-envoy-gateway", "envoy-gateway-release")
	return []testCase{
		{
			name:     "with-envoy-gateway",
			xr:       xr(obj{"argocd": obj{"enabled": "yes"}}),
			observed: list{envoyGatewayDeployed},
			expected: list{
				expect(releaseType, "test-cp-envoy-gateway", forProvider(obj{
					"chart": obj{
						"name":       "gateway-helm",
						"repository": "oci://docker.io/envoyproxy",
						"version":    "v1.8.2",
					},
					"namespace": "envoy-gateway-system",
				})),
				expect(objectType, "test-cp-envoy-proxy-config", manifest(obj{
					"kind": "EnvoyProxy",
					"spec": obj{"provider": obj{"kubernetes": obj{"envoyService": obj{
						"type":        "LoadBalancer",
						"annotations": obj{"service.beta.kubernetes.io/aws-load-balancer-type": "external"},
					}}}},
				})),
				expect(objectType, "test-cp-gateway-class", manifest(obj{
					"kind": "GatewayClass",
					"spec": obj{"controllerName": "gateway.envoyproxy.io/gatewayclass-controller"},
				})),
				// The order of deletion: Envoy Gateway outlives its GatewayClass, whose finalizer it removes, and its
				// EnvoyProxy, and the load balancer controller outlives Envoy Gateway.
				expect(usageType, "test-cp-usage-envoy-gateway-gateway-class", outlives(
					side("Release", "test-cp-envoy-gateway"), side("Object", "test-cp-gateway-class"))),
				expect(usageType, "test-cp-usage-envoy-gateway-envoy-proxy-config", outlives(
					side("Release", "test-cp-envoy-gateway"), side("Object", "test-cp-envoy-proxy-config"))),
				expect(usageType, "test-cp-usage-lbcontroller-envoy-gateway", outlives(
					side("Release", "test-cp-lb-controller"), side("Release", "test-cp-envoy-gateway"))),
			},
		},

		{
			name: "with-argocd",
			xr:   xr(obj{"argocd": argoCDOn}),
			expected: list{
				merge(expectImported(releaseType, "test-cp-argocd", "argocd"), obj{"spec": forProvider(obj{
					"chart":     obj{"name": "argo-cd", "repository": "https://argoproj.github.io/argo-helm"},
					"namespace": "argocd",
					"values":    obj{"configs": obj{"params": obj{"server.insecure": true}}},
				})}),
				exists(releaseType, "test-cp-envoy-gateway"),
				exists(usageType, "test-cp-usage-argocd-eks"),
				exists(usageType, "test-cp-usage-argocd-gateway-eks"),
				exists(usageType, "test-cp-usage-argocd-httproute-eks"),
				exists(roleType, "test-cp-lb-controller"),
				exists(usageType, "test-cp-usage-lbcontroller-eks"),
				exists(usageType, "test-cp-usage-envoy-gateway-eks"),
			},
		},

		// With cert-manager deployed the issuer and the certificate render, with Argo CD deployed the root Application,
		// and with Envoy Gateway deployed the Gateway and the HTTPRoute.
		{
			name: "with-argocd-deployed",
			xr:   xr(obj{"argocd": argoCDOn}),
			observed: list{
				deployedRelease("test-cp-certmanager", "certmanager-release"),
				deployedRelease("test-cp-argocd", "argocd-release"),
				envoyGatewayDeployed,
			},
			expected: list{
				expect(objectType, "test-cp-argocd-issuer", manifest(obj{
					"kind":     "ClusterIssuer",
					"metadata": obj{"name": "argocd-selfsigned"},
				})),
				expect(objectType, "test-cp-argocd-cert", manifest(obj{
					"kind": "Certificate",
					"spec": obj{
						"secretName": "argocd-server-tls",
						"issuerRef":  obj{"name": "argocd-selfsigned", "kind": "ClusterIssuer"},
					},
				})),
				expect(objectType, "test-cp-argocd-app", manifest(obj{
					"kind": "Application",
					"spec": obj{"source": obj{
						"repoURL":        "https://github.com/example/apps",
						"path":           ".",
						"targetRevision": "HEAD",
					}},
				})),
				expect(objectType, "test-cp-argocd-gateway", manifest(obj{
					"kind": "Gateway",
					"spec": obj{
						"gatewayClassName": "eg",
						"listeners": list{obj{
							"name":     "https",
							"protocol": "HTTPS",
							"port":     443,
							"hostname": "argocd.example.com",
							"tls": obj{
								"mode":            "Terminate",
								"certificateRefs": list{obj{"name": "argocd-server-tls"}},
							},
						}},
					},
				})),
				expect(objectType, "test-cp-argocd-httproute", manifest(obj{
					"kind": "HTTPRoute",
					"spec": obj{
						"parentRefs": list{obj{"name": "argocd"}},
						"hostnames":  list{"argocd.example.com"},
						"rules":      list{obj{"backendRefs": list{obj{"name": "argocd-server", "port": 80}}}},
					},
				})),
				// What holds the teardown until the Service of the Gateway's Envoy proxy is gone. Envoy Gateway names it
				// envoy-<ns>-<name>-<sha256(ns/name)[:8]>. It only observes, but deleting it waits until the load
				// balancer controller has removed the load balancer.
				expect(objectType, "test-cp-argocd-gateway-service", merge(
					policies(list{"Observe", "Delete"}),
					manifest(obj{
						"apiVersion": "v1",
						"kind":       "Service",
						"metadata":   obj{"name": "envoy-argocd-argocd-fc5d87d6", "namespace": "envoy-gateway-system"},
					}),
				)),
				// The Gateway goes first, while Envoy Gateway, its GatewayClass and its EnvoyProxy, which has the
				// annotations of the load balancer, are still there.
				expect(usageType, "test-cp-usage-gateway-class-argocd-gateway", outlives(
					side("Object", "test-cp-gateway-class"), side("Object", "test-cp-argocd-gateway"))),
				expect(usageType, "test-cp-usage-envoy-proxy-config-argocd-gateway", outlives(
					side("Object", "test-cp-envoy-proxy-config"), side("Object", "test-cp-argocd-gateway"))),
				expect(usageType, "test-cp-usage-argocd-gateway-service-argocd-gateway", outlives(
					side("Object", "test-cp-argocd-gateway-service"), side("Object", "test-cp-argocd-gateway"))),
				expect(usageType, "test-cp-usage-lbcontroller-argocd-gateway-service", outlives(
					side("Release", "test-cp-lb-controller"), side("Object", "test-cp-argocd-gateway-service"))),
			},
		},

		// Provision never deletes what it provisioned: the Object of the Envoy proxy's Service only observes, so
		// deleting the XR leaves the Service and its load balancer alone.
		{
			name:     "argocd-gateway-service-provision-never-deletes",
			xr:       xr(obj{"managementMode": "Provision", "argocd": argoCDOn}),
			observed: list{envoyGatewayDeployed},
			expected: list{expect(objectType, "test-cp-argocd-gateway-service", policies(list{"Observe"}))},
		},
	}
}
