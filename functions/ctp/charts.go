package main

// The versions of the Helm charts, except UXP's, which is a parameter. Each has
// a renovate comment that says where its updates come from.
const (
	// renovate: datasource=helm depName=cert-manager registryUrl=https://charts.jetstack.io
	certManagerVersion = "v1.22.0"

	// renovate: datasource=docker depName=envoyproxy/gateway-helm
	envoyGatewayVersion = "v1.8.2"

	// The policy in lb-controller-policy.json belongs to the controller of this
	// chart: a newer controller needs more actions.
	//
	// renovate: datasource=helm depName=aws-load-balancer-controller registryUrl=https://aws.github.io/eks-charts
	lbControllerVersion = "1.17.1"

	// renovate: datasource=helm depName=k8gb registryUrl=https://www.k8gb.io
	// Pinned: v0.20.0 ships both the legacy k8gb.absa.oss and the new k8gb.io
	// Gslb CRDs. The CRD version is the contract with whoever creates a Gslb, so
	// don't track the latest blindly.
	k8gbVersion = "v0.20.0"

	// renovate: datasource=helm depName=argo-cd registryUrl=https://argoproj.github.io/argo-helm
	argoCDVersion = "10.20.12"

	// renovate: datasource=helm depName=vpa registryUrl=https://charts.fairwinds.com/stable
	vpaVersion = "4.10.1"

	// renovate: datasource=helm depName=metrics-server registryUrl=https://kubernetes-sigs.github.io/metrics-server/
	metricsServerVersion = "3.14.0"

	// renovate: datasource=helm depName=knative-operator registryUrl=https://knative.github.io/operator
	knativeOperatorVersion = "v1.24.2"
)
