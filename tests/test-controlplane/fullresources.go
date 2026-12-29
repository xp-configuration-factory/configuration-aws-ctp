package main

// Everything that the XR with every add-on on composes: 82 resources, each written out whole with its name, annotations
// and spec. The cases that render it are in full.go.

import "fmt"

const fullNamespace = "platform"

var fullSubnets = list{
	obj{"availabilityZone": "eu-west-1a", "type": "public", "cidrBlock": "10.20.0.0/20"},
	obj{"availabilityZone": "eu-west-1b", "type": "public", "cidrBlock": "10.20.16.0/20"},
	obj{"availabilityZone": "eu-west-1c", "type": "public", "cidrBlock": "10.20.32.0/20"},
	obj{"availabilityZone": "eu-west-1a", "type": "private", "cidrBlock": "10.20.48.0/20"},
}

var fullParameters = obj{
	"id":                 "my-ctp",
	"region":             "eu-west-1",
	"providerConfigName": "aws-platform",
	"version":            "1.33",
	"nodes":              obj{"count": 5, "instanceType": "m6i.large"},
	"network":            obj{"vpcCidrBlock": "10.20.0.0/16", "subnets": fullSubnets},
	"accessConfig":       obj{"bootstrapClusterCreatorAdminPermissions": false, "authenticationMode": "API"},
	"iam":                obj{"principalArn": "arn:aws:iam::123456789012:role/platform-admin"},
	"uxp":                obj{"version": "2.3.0-up.2"},
	"backup": obj{
		"enabled":      "yes",
		"location":     "arn:aws:s3:::my-ctp-backups",
		"bucketRegion": "eu-north-1",
		"schedule":     "0 4 * * *",
		"installFrom":  obj{"location": "arn:aws:s3:::old-ctp-backups", "name": "old-ctp-042"},
	},
	"license": obj{"secretRef": obj{"name": "uxp-license-my-ctp", "namespace": "licenses"}},
	"providerVerticalPodAutoscaling": obj{
		"enabled":   "yes",
		"minCpu":    "150m",
		"maxCpu":    "3",
		"minMemory": "120Mi",
		"maxMemory": "3500Mi",
	},
	"knative": obj{"enabled": "yes"},
	// The strategy reaches nothing.
	"k8gb": obj{
		"enabled":       "yes",
		"dnsZone":       "gslb.apps.example.org",
		"parentZone":    "example.org",
		"clusterGeoTag": "eu-one",
		"strategy":      "roundRobin",
	},
	"argocd": obj{
		"enabled":  "yes",
		"hostname": "argocd.example.org",
		"url":      "https://git.example.org/apps",
	},
	"managementMode": "Full",
	"naming":         "Deterministic",
}

// composed is a composed resource. spec is what the function writes when every gate is open.
type composed struct {
	ref
	annotations obj
	spec        obj
}

// catalog is the composed resources by their composition resource names, in a fixed order.
type catalog struct {
	keys  []string
	byKey map[string]composed
}

func (c *catalog) add(key string, r ref, spec, annotations obj) {
	if _, ok := c.byKey[key]; ok {
		panic("resource " + key + " is there twice")
	}
	c.keys = append(c.keys, key)
	c.byKey[key] = composed{ref: r, annotations: merge(obj{resourceName: key}, annotations), spec: spec}
}

func (c *catalog) get(key string) composed {
	r, ok := c.byKey[key]
	if !ok {
		panic("no resource " + key)
	}
	return r
}

// inAWS adds a managed resource.
func (c *catalog) inAWS(key string, r ref, provider obj, opts ...option) {
	c.add(key, r, obj{
		"managementPolicies": list{"*"},
		"providerConfigRef":  obj{"kind": "ProviderConfig", "name": "aws-platform"},
		"forProvider":        provider,
	}, nil)
	c.apply(key, opts)
}

// taggedInAWS adds a managed resource with the identity tags, which an import finds it by.
func (c *catalog) taggedInAWS(key string, r ref, provider obj, opts ...option) {
	c.inAWS(key, r, merge(provider, obj{"tags": identityTags("my-ctp", key)}), opts...)
}

// inCluster adds an object in the new cluster.
func (c *catalog) inCluster(key, name string, m obj, opts ...option) {
	c.add(key, objectRef(name), obj{
		"managementPolicies": list{"*"},
		"providerConfigRef":  obj{"kind": "ProviderConfig", "name": "my-ctp"},
		"forProvider":        obj{"manifest": m},
	}, nil)
	c.apply(key, opts)
}

// chart adds a Helm release in the new cluster. provider has the rest of its forProvider.
func (c *catalog) chart(key, name, chartName, repository string, provider obj, opts ...option) {
	c.add(key, releaseRef(name), obj{
		"managementPolicies": list{"*"},
		"providerConfigRef":  obj{"kind": "ProviderConfig", "name": "my-ctp"},
		"forProvider": merge(provider, obj{
			"chart": obj{"name": chartName, "repository": repository, "version": anyValue{}},
		}),
	}, nil)
	c.apply(key, opts)
}

// usage adds a Usage: `of` isn't deleted before `by` is gone.
func (c *catalog) usage(key string, of, by ref, reason string, opts ...option) {
	c.add(key, ref{usageType, "my-ctp-" + key}, obj{
		"of": obj{
			"apiVersion":  of.apiVersion,
			"kind":        of.kind,
			"resourceRef": obj{"name": of.name, "namespace": fullNamespace},
		},
		"by":             obj{"apiVersion": by.apiVersion, "kind": by.kind, "resourceRef": obj{"name": by.name}},
		"reason":         reason,
		"replayDeletion": true,
	}, nil)
	c.apply(key, opts)
}

// option changes one thing about a resource that differs from the others of its sort.
type option func(*composed)

func (c *catalog) apply(key string, opts []option) {
	r := c.byKey[key]
	for _, opt := range opts {
		opt(&r)
	}
	c.byKey[key] = r
}

func withPolicies(p ...any) option { return withSpec("managementPolicies", list(p)) }

// withSpec sets the field at a path in the spec, "a.b".
func withSpec(path string, value any) option {
	return func(r *composed) { r.spec = set(r.spec, path, value) }
}

func withExternalName(name string) option {
	return func(r *composed) { r.annotations = merge(r.annotations, obj{externalName: name}) }
}

func releaseRef(name string) ref { return ref{releaseType, name} }
func objectRef(name string) ref  { return ref{objectType, name} }
func eipRef(index int) ref       { return ref{eipType, fmt.Sprintf("my-ctp-k8gb-eip-%d", index)} }

var fullResources = composeFull()

func composeFull() *catalog {
	c := &catalog{byKey: map[string]composed{}}
	addCluster(c)
	addBackup(c)
	addBackupAccess(c)
	addLicensedFeatures(c)
	addLoadBalancerController(c)
	addEnvoyGateway(c)
	addK8gb(c)
	addArgoCD(c)
	addUsages(c)
	if len(c.keys) != 82 {
		panic(fmt.Sprintf("%d resources, not 82", len(c.keys)))
	}
	return c
}

// The cluster, UXP and cert-manager.
func addCluster(c *catalog) {
	c.add("network", ref{networkType, "my-ctp"}, parameters(obj{
		"id":                 "my-ctp",
		"region":             "eu-west-1",
		"providerConfigName": "aws-platform",
		"managementPolicies": list{"*"},
		"vpcCidrBlock":       "10.20.0.0/16",
		"subnets":            fullSubnets,
	}), nil)
	c.add("eks-cluster", ref{eksType, "my-ctp"}, parameters(obj{
		"id":                 "my-ctp",
		"region":             "eu-west-1",
		"providerConfigName": "aws-platform",
		"managementPolicies": list{"*"},
		"version":            "1.33",
		"nodes":              obj{"count": 5, "instanceType": "m6i.large"},
		"accessConfig":       obj{"bootstrapClusterCreatorAdminPermissions": false, "authenticationMode": "API"},
		"iam":                obj{"principalArn": "arn:aws:iam::123456789012:role/platform-admin"},
		"naming":             "Deterministic",
	}), nil)
	c.chart("uxp-release", "my-ctp-uxp", "crossplane", "oci://xpkg.upbound.io/upbound", obj{
		"namespace":           "crossplane-system",
		"skipCreateNamespace": false,
		"wait":                true,
		"waitTimeout":         "20m",
		"values": obj{"upbound": obj{"manager": obj{
			"metering":          uxpMetering,
			"args":              list{"--enable-provider-vpa"},
			"customAnnotations": fullBackupRole,
		}}},
	}, withSpec("forProvider.chart.version", "2.3.0-up.2"))
	c.chart("certmanager-release", "my-ctp-certmanager", "cert-manager", "https://charts.jetstack.io", obj{
		"namespace":           "cert-manager",
		"skipCreateNamespace": false,
		"wait":                true,
		"set":                 list{obj{"name": "crds.enabled", "value": "true"}},
	})
}

// fullBackupRole is known once the EKS reports the cluster.
var fullBackupRole = roleAnnotation("arn:aws:iam::123456789012:role/my-ctp-backup-irsa")

var uxpMetering = obj{"podSecurityContext": obj{"fsGroup": 65532, "fsGroupChangePolicy": "OnRootMismatch"}}

// The backup. The bucket stays whatever happens to the XR.
func addBackup(c *catalog) {
	c.taggedInAWS("backup-bucket", ref{bucketType, "my-ctp-backup-bucket"}, obj{"region": "eu-north-1"},
		withPolicies("Observe", "Create", "Update", "LateInitialize"),
		withExternalName("my-ctp-backups"))
	c.inCluster("backup-config", "my-ctp-backup-config", obj{
		"apiVersion": "admin.uxp.upbound.io/v1beta1",
		"kind":       "BackupConfig",
		"metadata":   obj{"name": "my-ctp-backup"},
		"spec": obj{"objectStorage": obj{
			"provider":    "AWS",
			"bucket":      "my-ctp-backups",
			"credentials": obj{"source": "InjectedIdentity"},
			"config":      obj{"endpoint": "s3.amazonaws.com", "region": "eu-north-1"},
		}},
	})
	c.inCluster("backup-rbac", "my-ctp-backup-rbac", obj{
		"apiVersion": "rbac.authorization.k8s.io/v1",
		"kind":       "ClusterRole",
		"metadata":   obj{"name": "upbound-backup-storeconfigs"},
		"rules": list{obj{
			"apiGroups": list{"secrets.crossplane.io"},
			"resources": list{"storeconfigs"},
			"verbs":     list{"get", "list"},
		}},
	})
	c.inCluster("backup-rbac-binding", "my-ctp-backup-rbac-binding", obj{
		"apiVersion": "rbac.authorization.k8s.io/v1",
		"kind":       "ClusterRoleBinding",
		"metadata":   obj{"name": "upbound-backup-storeconfigs"},
		"roleRef": obj{
			"apiGroup": "rbac.authorization.k8s.io",
			"kind":     "ClusterRole",
			"name":     "upbound-backup-storeconfigs",
		},
		"subjects": list{obj{
			"kind":      "ServiceAccount",
			"name":      "upbound-controller-manager",
			"namespace": "crossplane-system",
		}},
	})
	c.inCluster("backup-schedule", "my-ctp-backup-schedule", obj{
		"apiVersion": "admin.uxp.upbound.io/v1beta1",
		"kind":       "BackupSchedule",
		"metadata":   obj{"name": "my-ctp-schedule"},
		"spec": obj{
			"schedule":  "0 4 * * *",
			"configRef": obj{"name": "my-ctp-backup"},
			"excludedResources": list{
				"backups.admin.uxp.upbound.io",
				"backupschedules.admin.uxp.upbound.io",
				"restores.admin.uxp.upbound.io",
			},
		},
	})
	c.inCluster("backup-restore", "my-ctp-backup-restore", obj{
		"apiVersion": "admin.uxp.upbound.io/v1beta1",
		"kind":       "Restore",
		"metadata":   obj{"name": "my-ctp-restore"},
		"spec":       obj{"configRef": obj{"name": "my-ctp-backup-source"}, "backupName": "old-ctp-042"},
	}, withPolicies("Observe", "Create"))
	// No region: the one of the source bucket isn't known, and a wrong one fails.
	c.inCluster("backup-source-config", "my-ctp-backup-source-config", obj{
		"apiVersion": "admin.uxp.upbound.io/v1beta1",
		"kind":       "BackupConfig",
		"metadata":   obj{"name": "my-ctp-backup-source"},
		"spec": obj{"objectStorage": obj{
			"provider":    "AWS",
			"bucket":      "old-ctp-backups",
			"credentials": obj{"source": "InjectedIdentity"},
			"config":      obj{"endpoint": "s3.amazonaws.com"},
		}},
	})
}

// UXP's AWS access for the backup. The IAM documents are strings: another string with the same meaning is an update of
// every role and policy there is.
func addBackupAccess(c *catalog) {
	c.taggedInAWS("oidc-provider", ref{oidcProviderType, "my-ctp-oidc"}, obj{
		"url":            "https://oidc.eks.eu-west-1.amazonaws.com/id/ABC123XYZ",
		"clientIdList":   list{"sts.amazonaws.com"},
		"thumbprintList": list{"9e99a48a9960b14926bb7f3b02e22da2b0ab7280"},
	})
	c.taggedInAWS("backup-irsa-role", ref{roleType, "my-ctp-backup-irsa"}, obj{
		"assumeRolePolicy": `{"Version": "2012-10-17", "Statement": [{"Effect": "Allow", ` +
			`"Principal": {"Federated": "arn:aws:iam::123456789012:oidc-provider/` +
			`oidc.eks.eu-west-1.amazonaws.com/id/ABC123XYZ"}, ` +
			`"Action": "sts:AssumeRoleWithWebIdentity", ` +
			`"Condition": {"StringEquals": {"oidc.eks.eu-west-1.amazonaws.com/id/ABC123XYZ:sub": ` +
			`"system:serviceaccount:crossplane-system:upbound-controller-manager"}}}]}`,
	})
	c.taggedInAWS("backup-s3-policy", ref{policyType, "my-ctp-backup-s3"}, obj{
		"policy": `{"Version": "2012-10-17", "Statement": [{"Effect": "Allow", ` +
			`"Action": ["s3:ListBucket", "s3:GetObject", "s3:PutObject", "s3:DeleteObject"], ` +
			`"Resource": ["arn:aws:s3:::my-ctp-backups", "arn:aws:s3:::my-ctp-backups/*"]}, ` +
			`{"Effect": "Allow", "Action": ["s3:ListBucket", "s3:GetBucketLocation", "s3:GetObject"], ` +
			`"Resource": ["arn:aws:s3:::old-ctp-backups", "arn:aws:s3:::old-ctp-backups/*"]}]}`,
	})
	c.inAWS("backup-policy-attachment", ref{roleAttachmentType, "my-ctp-backup-attach"}, obj{
		"roleRef":      obj{"name": "my-ctp-backup-irsa"},
		"policyArnRef": obj{"name": "my-ctp-backup-s3"},
	})
	// Both patch what the chart of UXP installed, so neither may delete it.
	neverDeleted := withPolicies(provisionPolicies...)
	c.inCluster("backup-sa", "my-ctp-backup-sa", obj{
		"apiVersion": "v1",
		"kind":       "ServiceAccount",
		"metadata": obj{
			"name":      "upbound-controller-manager",
			"namespace": "crossplane-system",
			"annotations": obj{
				"eks.amazonaws.com/role-arn": "arn:aws:iam::123456789012:role/my-ctp-backup-irsa",
			},
		},
	}, neverDeleted)
	c.inCluster("controller-restart", "my-ctp-controller-restart", obj{
		"apiVersion": "apps/v1",
		"kind":       "Deployment",
		"metadata": obj{
			"name":        "upbound-controller-manager",
			"namespace":   "crossplane-system",
			"annotations": obj{"kubectl.kubernetes.io/restartedAt": "{{ now }}"},
		},
	}, neverDeleted)
}

// The license, and the UXP features that need one.
func addLicensedFeatures(c *catalog) {
	c.inCluster("uxp-license-secret", "my-ctp-uxp-license-secret", obj{
		"apiVersion": "v1",
		"kind":       "Secret",
		"metadata":   obj{"name": "uxp-license-my-ctp", "namespace": "crossplane-system"},
		"type":       "Opaque",
		"data":       obj{},
	}, withSpec("references", list{obj{
		"patchesFrom": obj{
			"apiVersion": "v1",
			"kind":       "Secret",
			"name":       "uxp-license-my-ctp",
			"namespace":  "licenses",
			"fieldPath":  `data["license.json"]`,
		},
		"toFieldPath": `data["license.json"]`,
	}}))
	c.inCluster("uxp-license", "my-ctp-uxp-license", obj{
		"apiVersion": "licensing.upbound.io/v1alpha1",
		"kind":       "License",
		"metadata":   obj{"name": "uxp"},
		"spec":       obj{"secretRef": obj{"name": "uxp-license-my-ctp", "namespace": "crossplane-system"}},
	})
	c.chart("vpa-release", "my-ctp-vpa", "vpa", "https://charts.fairwinds.com/stable",
		obj{"namespace": "kube-system", "skipCreateNamespace": false, "wait": true})
	c.chart("metrics-server-release", "my-ctp-metrics-server",
		"metrics-server", "https://kubernetes-sigs.github.io/metrics-server/",
		obj{"namespace": "kube-system", "skipCreateNamespace": false, "wait": true})
	c.chart("knative-operator-release", "my-ctp-knative-operator",
		"knative-operator", "https://knative.github.io/operator",
		obj{"namespace": "default", "skipCreateNamespace": false, "wait": true},
		withPolicies("Create", "Observe"))
	c.inCluster("knative-serving-ns", "my-ctp-knative-serving-ns", obj{
		"apiVersion": "v1",
		"kind":       "Namespace",
		"metadata":   obj{"name": "knative-serving"},
	})
	c.inCluster("knative-serving-cr", "my-ctp-knative-serving-cr", obj{
		"apiVersion": "operator.knative.dev/v1beta1",
		"kind":       "KnativeServing",
		"metadata":   obj{"name": "knative-serving", "namespace": "knative-serving"},
		"spec":       obj{"config": obj{"network": obj{"auto-tls": "Enabled", "http-protocol": "Redirected"}}},
	})
	c.inCluster("upbound-runtime-config", "my-ctp-upbound-runtime-config", obj{
		"apiVersion": "pkg.upbound.io/v1beta1",
		"kind":       "UpboundRuntimeConfig",
		"metadata":   obj{"name": "default"},
		"spec": obj{
			"capabilities": list{"ProviderVPA"},
			"verticalPodAutoscalerTemplate": autoscalerTemplate(obj{
				"minAllowed": obj{"cpu": "150m", "memory": "120Mi"},
				"maxAllowed": obj{"cpu": "3", "memory": "3500Mi"},
			}),
		},
	})
}

var podIdentityRef = ref{podIdentityType, "my-ctp-lb-controller-pia"}

// The AWS Load Balancer Controller. Its policy is the one published for its version.
func addLoadBalancerController(c *catalog) {
	c.taggedInAWS("lb-controller-role", ref{roleType, "my-ctp-lb-controller"}, obj{
		"assumeRolePolicy": `{"Version": "2012-10-17", "Statement": [{"Effect": "Allow", ` +
			`"Principal": {"Service": "pods.eks.amazonaws.com"}, ` +
			`"Action": ["sts:AssumeRole", "sts:TagSession"]}]}`,
	})
	c.taggedInAWS("lb-controller-policy", ref{policyType, "my-ctp-lb-controller"}, obj{"policy": lbControllerPolicy})
	c.inAWS("lb-controller-attach", ref{roleAttachmentType, "my-ctp-lb-controller-attach"}, obj{
		"roleRef":      obj{"name": "my-ctp-lb-controller"},
		"policyArnRef": obj{"name": "my-ctp-lb-controller"},
	})
	c.taggedInAWS("lb-controller-pia", podIdentityRef, obj{
		"region":         "eu-west-1",
		"clusterName":    "my-ctp-cluster",
		"namespace":      "kube-system",
		"serviceAccount": "aws-load-balancer-controller",
		"roleArn":        "arn:aws:iam::123456789012:role/my-ctp-lb-controller",
	})
	c.chart("lb-controller-release", "my-ctp-lb-controller",
		"aws-load-balancer-controller", "https://aws.github.io/eks-charts", obj{
			"namespace":           "kube-system",
			"skipCreateNamespace": true,
			"wait":                true,
			"values": obj{
				"clusterName":                 "my-ctp-cluster",
				"region":                      "eu-west-1",
				"vpcId":                       "vpc-0abc123",
				"enableServiceMutatorWebhook": false,
				"serviceAccount":              obj{"name": "aws-load-balancer-controller"},
				// No pods before the association is Ready.
				"replicaCount": 0,
			},
		})
}

var loadBalancerAnnotations = obj{
	"service.beta.kubernetes.io/aws-load-balancer-type":            "external",
	"service.beta.kubernetes.io/aws-load-balancer-nlb-target-type": "instance",
	"service.beta.kubernetes.io/aws-load-balancer-scheme":          "internet-facing",
	"service.beta.kubernetes.io/aws-load-balancer-attributes":      "load_balancing.cross_zone.enabled=true",
}

func addEnvoyGateway(c *catalog) {
	c.chart("envoy-gateway-release", "my-ctp-envoy-gateway", "gateway-helm", "oci://docker.io/envoyproxy",
		obj{"namespace": "envoy-gateway-system", "skipCreateNamespace": false, "wait": true})
	c.inCluster("envoy-proxy-config", "my-ctp-envoy-proxy-config", obj{
		"apiVersion": "gateway.envoyproxy.io/v1alpha1",
		"kind":       "EnvoyProxy",
		"metadata":   obj{"name": "eg-proxy", "namespace": "envoy-gateway-system"},
		"spec": obj{"provider": obj{
			"type": "Kubernetes",
			"kubernetes": obj{"envoyService": obj{
				"type":        "LoadBalancer",
				"annotations": loadBalancerAnnotations,
			}},
		}},
	})
	c.inCluster("gateway-class", "my-ctp-gateway-class", obj{
		"apiVersion": "gateway.networking.k8s.io/v1",
		"kind":       "GatewayClass",
		"metadata":   obj{"name": "eg"},
		"spec": obj{
			"controllerName": "gateway.envoyproxy.io/gatewayclass-controller",
			"parametersRef": obj{
				"group":     "gateway.envoyproxy.io",
				"kind":      "EnvoyProxy",
				"name":      "eg-proxy",
				"namespace": "envoy-gateway-system",
			},
		},
	})
}

// k8gb: one Elastic IP per public subnet, all of them on the load balancer of CoreDNS.
func addK8gb(c *catalog) {
	for i := range 3 {
		c.taggedInAWS(fmt.Sprintf("k8gb-eip-%d", i), eipRef(i), obj{"domain": "vpc", "region": "eu-west-1"})
	}
	c.chart("k8gb-release", "my-ctp-k8gb", "k8gb", "https://www.k8gb.io", obj{
		"namespace":           "k8gb",
		"skipCreateNamespace": false,
		"wait":                false,
		"values": obj{
			"k8gb": obj{
				"deployCrds":             true,
				"deployRbac":             true,
				"clusterGeoTag":          "eu-one",
				"extGslbClustersGeoTags": "",
				"dnsZones": list{
					obj{"loadBalancedZone": "gslb.apps.example.org", "parentZone": "example.org"},
				},
				"edgeDNSServers": list{"1.1.1.1"},
			},
			"extdns": obj{"enabled": false},
			"coredns": obj{
				"serviceType": "LoadBalancer",
				"service": obj{"annotations": merge(loadBalancerAnnotations, obj{
					"service.beta.kubernetes.io/aws-load-balancer-enable-tcp-udp-listener": "true",
					"service.beta.kubernetes.io/aws-load-balancer-eip-allocations":         "eipalloc-000,eipalloc-001,eipalloc-002",
				})},
			},
		},
	}, withExternalName("k8gb"), withSpec("rollbackLimit", 3))
	c.inCluster("k8gb-coredns-observe", "my-ctp-k8gb-coredns", obj{
		"apiVersion": "v1",
		"kind":       "Service",
		"metadata":   obj{"name": "k8gb-coredns", "namespace": "k8gb"},
	}, withPolicies("Observe", "Delete"))
	c.inCluster("k8gb-zone-delegation-observe", "my-ctp-k8gb-zone-delegation", obj{
		"apiVersion": "v1",
		"kind":       "ConfigMap",
		"metadata":   obj{"name": "k8gb-zone-delegation", "namespace": "k8gb"},
	}, withPolicies("Observe"), withSpec("readiness", obj{
		"policy":   "DeriveFromCelQuery",
		"celQuery": "has(object.data) && size(object.data) > 0",
	}))
	c.inCluster("k8gb-bootstrap-nudge", "my-ctp-k8gb-bootstrap-nudge", obj{
		"apiVersion": "v1",
		"kind":       "Service",
		"metadata": obj{
			"name":        "k8gb-bootstrap-nudge",
			"namespace":   "default",
			"labels":      obj{"app.kubernetes.io/name": "coredns"},
			"annotations": obj{"upbound.io/k8gb-bootstrap": "idle"},
		},
		"spec": obj{"clusterIP": "None"},
	})
}

func addArgoCD(c *catalog) {
	c.chart("argocd-release", "my-ctp-argocd", "argo-cd", "https://argoproj.github.io/argo-helm", obj{
		"namespace":           "argocd",
		"skipCreateNamespace": false,
		"wait":                true,
		"values":              obj{"configs": obj{"params": obj{"server.insecure": true}}},
	}, withExternalName("argocd"))
	c.inCluster("argocd-gateway", "my-ctp-argocd-gateway", obj{
		"apiVersion": "gateway.networking.k8s.io/v1",
		"kind":       "Gateway",
		"metadata":   obj{"name": "argocd", "namespace": "argocd"},
		"spec": obj{
			"gatewayClassName": "eg",
			"listeners": list{obj{
				"name":          "https",
				"protocol":      "HTTPS",
				"port":          443,
				"hostname":      "argocd.example.org",
				"allowedRoutes": obj{"namespaces": obj{"from": "Same"}},
				"tls": obj{
					"mode":            "Terminate",
					"certificateRefs": list{obj{"name": "argocd-server-tls"}},
				},
			}},
		},
	})
	c.inCluster("argocd-httproute", "my-ctp-argocd-httproute", obj{
		"apiVersion": "gateway.networking.k8s.io/v1",
		"kind":       "HTTPRoute",
		"metadata":   obj{"name": "argocd-server", "namespace": "argocd"},
		"spec": obj{
			"parentRefs": list{obj{"name": "argocd", "sectionName": "https"}},
			"hostnames":  list{"argocd.example.org"},
			"rules":      list{obj{"backendRefs": list{obj{"name": "argocd-server", "port": 80}}}},
		},
	})
	c.inCluster("argocd-gateway-service", "my-ctp-argocd-gateway-service", obj{
		"apiVersion": "v1",
		"kind":       "Service",
		"metadata":   obj{"name": "envoy-argocd-argocd-fc5d87d6", "namespace": "envoy-gateway-system"},
	}, withPolicies("Observe", "Delete"))
	c.inCluster("argocd-issuer", "my-ctp-argocd-issuer", obj{
		"apiVersion": "cert-manager.io/v1",
		"kind":       "ClusterIssuer",
		"metadata":   obj{"name": "argocd-selfsigned"},
		"spec":       obj{"selfSigned": obj{}},
	})
	c.inCluster("argocd-cert", "my-ctp-argocd-cert", obj{
		"apiVersion": "cert-manager.io/v1",
		"kind":       "Certificate",
		"metadata":   obj{"name": "argocd-server-cert", "namespace": "argocd"},
		"spec": obj{
			"secretName": "argocd-server-tls",
			"dnsNames":   list{"argocd.example.org"},
			"issuerRef":  obj{"name": "argocd-selfsigned", "kind": "ClusterIssuer"},
		},
	})
	c.inCluster("argocd-app", "my-ctp-argocd-app", obj{
		"apiVersion": "argoproj.io/v1alpha1",
		"kind":       "Application",
		"metadata":   obj{"name": "root", "namespace": "argocd"},
		"spec": obj{
			"project":     "default",
			"source":      obj{"repoURL": "https://git.example.org/apps", "path": ".", "targetRevision": "HEAD"},
			"destination": obj{"server": "https://kubernetes.default.svc", "namespace": "default"},
			"syncPolicy":  obj{"automated": obj{"prune": true, "selfHeal": true}},
		},
	})
}

// The order of deletion.
func addUsages(c *catalog) {
	var (
		network          = ref{networkType, "my-ctp"}
		eks              = ref{eksType, "my-ctp"}
		uxp              = releaseRef("my-ctp-uxp")
		lbController     = releaseRef("my-ctp-lb-controller")
		envoyGateway     = releaseRef("my-ctp-envoy-gateway")
		k8gb             = releaseRef("my-ctp-k8gb")
		coreDNS          = objectRef("my-ctp-k8gb-coredns")
		envoyProxyConfig = objectRef("my-ctp-envoy-proxy-config")
		gatewayClass     = objectRef("my-ctp-gateway-class")
		argoCDGateway    = objectRef("my-ctp-argocd-gateway")
		gatewayService   = objectRef("my-ctp-argocd-gateway-service")
	)

	// Nothing in the cluster outlives it, and it doesn't outlive the network.
	c.usage("usage-eks-network", network, eks,
		"EKS cluster must be fully deleted before VPC/subnets are removed")
	c.usage("usage-release-eks", eks, uxp,
		"UXP Helm Release must finish uninstalling before the EKS cluster is deleted")
	c.usage("usage-lbcontroller-eks", eks, lbController,
		"AWS Load Balancer Controller Release must finish uninstalling before the EKS cluster is deleted")
	c.usage("usage-envoy-gateway-eks", eks, envoyGateway,
		"Envoy Gateway Release must finish uninstalling before the EKS cluster is deleted")
	c.usage("usage-envoy-proxy-config-eks", eks, envoyProxyConfig,
		"Envoy Gateway envoy-proxy-config Object must be removed before the EKS cluster is deleted")
	c.usage("usage-gateway-class-eks", eks, gatewayClass,
		"Envoy Gateway gateway-class Object must be removed before the EKS cluster is deleted")
	c.usage("usage-k8gb-eks", eks, k8gb,
		"k8gb Release must finish uninstalling before the EKS cluster is deleted")
	c.usage("usage-k8gb-coredns-eks", eks, coreDNS,
		"k8gb CoreDNS observe Object must be removed before the EKS cluster is deleted")
	c.usage("usage-k8gb-zone-delegation-eks", eks, objectRef("my-ctp-k8gb-zone-delegation"),
		"k8gb zone ConfigMap observe Object must be removed before the EKS cluster is deleted")
	c.usage("usage-k8gb-bootstrap-nudge-eks", eks, objectRef("my-ctp-k8gb-bootstrap-nudge"),
		"k8gb bootstrap nudge Object must be removed before the EKS cluster is deleted")
	c.usage("usage-argocd-eks", eks, releaseRef("my-ctp-argocd"),
		"ArgoCD Release must finish uninstalling before the EKS cluster is deleted")
	c.usage("usage-argocd-issuer-eks", eks, objectRef("my-ctp-argocd-issuer"),
		"ArgoCD argocd-issuer Object must be removed before the EKS cluster is deleted")
	c.usage("usage-argocd-cert-eks", eks, objectRef("my-ctp-argocd-cert"),
		"ArgoCD argocd-cert Object must be removed before the EKS cluster is deleted")
	c.usage("usage-argocd-gateway-eks", eks, argoCDGateway,
		"ArgoCD argocd-gateway Object must be removed before the EKS cluster is deleted")
	c.usage("usage-argocd-httproute-eks", eks, objectRef("my-ctp-argocd-httproute"),
		"ArgoCD argocd-httproute Object must be removed before the EKS cluster is deleted")
	c.usage("usage-argocd-app-eks", eks, objectRef("my-ctp-argocd-app"),
		"ArgoCD argocd-app Object must be removed before the EKS cluster is deleted")

	// The load balancer controller outlives all that owns a load balancer, and its own access to AWS outlives it.
	c.usage("usage-lb-controller-pia-release", podIdentityRef, lbController,
		"AWS Load Balancer Controller needs its PodIdentityAssociation until it has deleted its load balancers")
	c.usage("usage-lb-controller-attach-release", ref{roleAttachmentType, "my-ctp-lb-controller-attach"}, lbController,
		"AWS Load Balancer Controller needs its RolePolicyAttachment until it has deleted its load balancers")
	c.usage("usage-lb-controller-role-release", ref{roleType, "my-ctp-lb-controller"}, lbController,
		"AWS Load Balancer Controller needs its Role until it has deleted its load balancers")
	c.usage("usage-lb-controller-policy-release", ref{policyType, "my-ctp-lb-controller"}, lbController,
		"AWS Load Balancer Controller needs its Policy until it has deleted its load balancers")
	c.usage("usage-lbcontroller-envoy-gateway", lbController, envoyGateway,
		"AWS Load Balancer Controller must outlive Envoy Gateway so it deletes the Envoy proxy NLB")
	c.usage("usage-lbcontroller-k8gb", lbController, k8gb,
		"AWS Load Balancer Controller must outlive the k8gb Release so it deletes the CoreDNS NLB (and frees its "+
			"EIPs) before the controller is removed",
		// The one Usage that gives no namespace.
		withSpec("of.resourceRef", obj{"name": lbController.name}))
	c.usage("usage-lbcontroller-k8gb-coredns", lbController, coreDNS,
		"AWS Load Balancer Controller must outlive the k8gb CoreDNS Service so it deletes its NLB")
	c.usage("usage-lbcontroller-argocd-gateway-service", lbController, gatewayService,
		"AWS Load Balancer Controller must outlive the ArgoCD Gateway's Envoy proxy Service so it deletes its NLB")
	for i := range 3 {
		c.usage(fmt.Sprintf("usage-k8gb-eip-%d-release", i), eipRef(i), k8gb,
			"CoreDNS Elastic IP must be released only after the k8gb Release (and its NLB) is gone")
		c.usage(fmt.Sprintf("usage-k8gb-eip-%d-coredns", i), eipRef(i), coreDNS,
			"CoreDNS Elastic IP must be released only after the CoreDNS Service (and its NLB) is gone")
	}

	// Envoy Gateway finalizes what it is configured by, and Argo CD's Gateway goes before that.
	c.usage("usage-envoy-gateway-gateway-class", envoyGateway, gatewayClass,
		"Envoy Gateway must outlive its gateway-class Object so it can finalize it")
	c.usage("usage-envoy-gateway-envoy-proxy-config", envoyGateway, envoyProxyConfig,
		"Envoy Gateway must outlive its envoy-proxy-config Object so it can finalize it")
	c.usage("usage-gateway-class-argocd-gateway", gatewayClass, argoCDGateway,
		"The ArgoCD Gateway must be removed before its gateway-class Object")
	c.usage("usage-envoy-proxy-config-argocd-gateway", envoyProxyConfig, argoCDGateway,
		"The ArgoCD Gateway must be removed before its envoy-proxy-config Object")
	c.usage("usage-argocd-gateway-service-argocd-gateway", gatewayService, argoCDGateway,
		"The ArgoCD Gateway must be removed before its argocd-gateway-service Object")
}
