"""The control plane with every add-on on, in the states it goes through.

RESOURCES has everything that XR composes, 81 resources, each written out whole: name,
annotations and spec, with no key left unnamed (_exact.py). The cases below it render the XR
with nothing observed, with every gate open, settled, and settled with one gate closed.

The XR's name, its id and its namespace differ, and so does every parameter from its default
and from every other one. The names of the composed resources come from the id, their
namespace from the XR.

An observed resource keeps its observed name in the render, whatever the function calls it.
So a name is only proven where the resource isn't observed: in the first render, or once the
gates are open.
"""

from copy import deepcopy

from test._exact import SET, exact, metadata, resource_refs

NAMESPACE = 'platform'
RESOURCE_NAME = 'crossplane.io/composition-resource-name'
EXTERNAL_NAME = 'crossplane.io/external-name'
READY = 'crossplane.io/ready'

SUBNETS = [{'availabilityZone': 'eu-west-1a', 'type': 'public', 'cidrBlock': '10.20.0.0/20'},
           {'availabilityZone': 'eu-west-1b', 'type': 'public', 'cidrBlock': '10.20.16.0/20'},
           {'availabilityZone': 'eu-west-1c', 'type': 'public', 'cidrBlock': '10.20.32.0/20'},
           {'availabilityZone': 'eu-west-1a', 'type': 'private', 'cidrBlock': '10.20.48.0/20'}]

PARAMETERS = {
    'id': 'my-ctp',
    'region': 'eu-west-1',
    'providerConfigName': 'aws-platform',
    'version': '1.33',
    'nodes': {'count': 5, 'instanceType': 'm6i.large'},
    'network': {'vpcCidrBlock': '10.20.0.0/16', 'subnets': SUBNETS},
    'accessConfig': {'bootstrapClusterCreatorAdminPermissions': False,
                     'authenticationMode': 'API'},
    'iam': {'principalArn': 'arn:aws:iam::123456789012:role/platform-admin'},
    'uxp': {'version': '2.3.0-up.2'},
    'backup': {'enabled': 'yes',
               'location': 'arn:aws:s3:::my-ctp-backups',
               'bucketRegion': 'eu-north-1',
               'schedule': '0 4 * * *',
               'installFrom': {'location': 'arn:aws:s3:::old-ctp-backups',
                               'name': 'old-ctp-042'}},
    'license': {'secretRef': {'name': 'uxp-license-my-ctp', 'namespace': 'licenses'}},
    # The bounds reach nothing: UXP's values below have no key for them.
    'providerVerticalPodAutoscaling': {'enabled': 'yes',
                                       'minCpu': '150m',
                                       'maxCpu': '3',
                                       'minMemory': '120Mi',
                                       'maxMemory': '3500Mi'},
    'knative': {'enabled': 'yes'},
    # Nor does the strategy.
    'k8gb': {'enabled': 'yes',
             'dnsZone': 'gslb.apps.example.org',
             'parentZone': 'example.org',
             'clusterGeoTag': 'eu-one',
             'strategy': 'roundRobin'},
    'argocd': {'enabled': 'yes',
               'hostname': 'argocd.example.org',
               'url': 'https://git.example.org/apps'},
    'managementMode': 'Full',
    'naming': 'Deterministic',
}

# --- What the XR composes: {composition-resource-name: resource} ---

RESOURCES = {}

EKS = ('aws.platform.upbound.io/v1alpha1', 'EKS', 'my-ctp')
NETWORK = ('aws.platform.upbound.io/v1alpha1', 'Network', 'my-ctp')


def release_ref(name):
    return ('helm.m.crossplane.io/v1beta1', 'Release', name)


def object_ref(name):
    return ('kubernetes.m.crossplane.io/v1alpha1', 'Object', name)


def iam_ref(kind, name):
    return ('iam.aws.m.upbound.io/v1beta1', kind, name)


def eip_ref(index):
    return ('ec2.aws.m.upbound.io/v1beta1', 'EIP', f'my-ctp-k8gb-eip-{index}')


def add(key, ref, spec, annotations=None):
    api_version, kind, name = ref
    RESOURCES[key] = {'apiVersion': api_version,
                      'kind': kind,
                      'metadata': {'name': name,
                                   'annotations': {RESOURCE_NAME: key, **(annotations or {})}},
                      'spec': spec}


def in_aws(key, ref, for_provider, policies=('*',), annotations=None, tagged=True):
    """A managed resource. The identity tags are what an import finds it by."""
    if tagged:
        for_provider['tags'] = {'upbound.io/ctp-id': 'my-ctp', 'upbound.io/ctp-resource': key}
    add(key, ref, {'managementPolicies': list(policies),
                   'providerConfigRef': {'kind': 'ProviderConfig', 'name': 'aws-platform'},
                   'forProvider': for_provider}, annotations)


def in_cluster(key, name, manifest, policies=('*',), **spec):
    """An object in the new cluster."""
    add(key, object_ref(name), {'managementPolicies': list(policies),
                                'providerConfigRef': {'kind': 'ProviderConfig', 'name': 'my-ctp'},
                                'forProvider': {'manifest': manifest}, **spec})


def chart(key, name, chart_name, repository, for_provider, version=SET, policies=('*',),
          external_name=None, **spec):
    """A Helm release in the new cluster."""
    add(key, release_ref(name),
        {'managementPolicies': list(policies),
         'providerConfigRef': {'kind': 'ProviderConfig', 'name': 'my-ctp'},
         'forProvider': {'chart': {'name': chart_name, 'repository': repository,
                                   'version': version}, **for_provider}, **spec},
        {EXTERNAL_NAME: external_name} if external_name else None)


def usage(key, of, by, reason, of_namespace=True):
    """`of` isn't deleted before `by` is gone."""
    used = {'name': of[2], **({'namespace': NAMESPACE} if of_namespace else {})}
    add(key, ('protection.crossplane.io/v1beta1', 'Usage', f'my-ctp-{key}'),
        {'of': {'apiVersion': of[0], 'kind': of[1], 'resourceRef': used},
         'by': {'apiVersion': by[0], 'kind': by[1], 'resourceRef': {'name': by[2]}},
         'reason': reason,
         'replayDeletion': True})


# The cluster, UXP and cert-manager.
add('network', NETWORK,
    {'parameters': {'id': 'my-ctp',
                    'region': 'eu-west-1',
                    'providerConfigName': 'aws-platform',
                    'managementPolicies': ['*'],
                    'vpcCidrBlock': '10.20.0.0/16',
                    'subnets': SUBNETS}})
add('eks-cluster', EKS,
    {'parameters': {'id': 'my-ctp',
                    'region': 'eu-west-1',
                    'providerConfigName': 'aws-platform',
                    'managementPolicies': ['*'],
                    'version': '1.33',
                    'nodes': {'count': 5, 'instanceType': 'm6i.large'},
                    'accessConfig': {'bootstrapClusterCreatorAdminPermissions': False,
                                     'authenticationMode': 'API'},
                    'iam': {'principalArn': 'arn:aws:iam::123456789012:role/platform-admin'},
                    'naming': 'Deterministic'}})
chart('uxp-release', 'my-ctp-uxp', 'crossplane', 'oci://xpkg.upbound.io/upbound',
      {'namespace': 'crossplane-system',
       'skipCreateNamespace': False,
       'wait': True,
       'waitTimeout': '20m',
       'values': {'upbound': {'manager': {
           'metering': {'podSecurityContext': {'fsGroup': 65532,
                                               'fsGroupChangePolicy': 'OnRootMismatch'}},
           'args': ['--enable-provider-vpa']}}}},
      version='2.3.0-up.2')
chart('certmanager-release', 'my-ctp-certmanager', 'cert-manager', 'https://charts.jetstack.io',
      {'namespace': 'cert-manager',
       'skipCreateNamespace': False,
       'wait': True,
       'set': [{'name': 'crds.enabled', 'value': 'true'}]})

# The backup. The bucket stays whatever happens to the XR.
in_aws('backup-bucket', ('s3.aws.m.upbound.io/v1beta1', 'Bucket', 'my-ctp-backup-bucket'),
       {'region': 'eu-north-1'},
       policies=('Observe', 'Create', 'Update', 'LateInitialize'),
       annotations={EXTERNAL_NAME: 'my-ctp-backups'})
in_cluster('backup-config', 'my-ctp-backup-config',
           {'apiVersion': 'admin.uxp.upbound.io/v1beta1',
            'kind': 'BackupConfig',
            'metadata': {'name': 'my-ctp-backup'},
            'spec': {'objectStorage': {'provider': 'AWS',
                                       'bucket': 'my-ctp-backups',
                                       'credentials': {'source': 'InjectedIdentity'},
                                       'config': {'endpoint': 's3.amazonaws.com',
                                                  'region': 'eu-north-1'}}}})
in_cluster('backup-rbac', 'my-ctp-backup-rbac',
           {'apiVersion': 'rbac.authorization.k8s.io/v1',
            'kind': 'ClusterRole',
            'metadata': {'name': 'upbound-backup-storeconfigs'},
            'rules': [{'apiGroups': ['secrets.crossplane.io'],
                       'resources': ['storeconfigs'],
                       'verbs': ['get', 'list']}]})
in_cluster('backup-rbac-binding', 'my-ctp-backup-rbac-binding',
           {'apiVersion': 'rbac.authorization.k8s.io/v1',
            'kind': 'ClusterRoleBinding',
            'metadata': {'name': 'upbound-backup-storeconfigs'},
            'roleRef': {'apiGroup': 'rbac.authorization.k8s.io',
                        'kind': 'ClusterRole',
                        'name': 'upbound-backup-storeconfigs'},
            'subjects': [{'kind': 'ServiceAccount',
                          'name': 'upbound-controller-manager',
                          'namespace': 'crossplane-system'}]})
in_cluster('backup-schedule', 'my-ctp-backup-schedule',
           {'apiVersion': 'admin.uxp.upbound.io/v1beta1',
            'kind': 'BackupSchedule',
            'metadata': {'name': 'my-ctp-schedule'},
            'spec': {'schedule': '0 4 * * *', 'configRef': {'name': 'my-ctp-backup'}}})
in_cluster('backup-restore', 'my-ctp-backup-restore',
           {'apiVersion': 'admin.uxp.upbound.io/v1beta1',
            'kind': 'Restore',
            'metadata': {'name': 'my-ctp-restore'},
            'spec': {'backupRef': {'name': 'old-ctp-042'},
                     'backupLocation': {'provider': 'AWS',
                                        'bucket': 'old-ctp-backups',
                                        'credentials': {'source': 'InjectedIdentity'},
                                        'config': {'endpoint': 's3.amazonaws.com',
                                                   'region': 'eu-north-1'}}}})

# UXP's AWS access for the backup. The IAM documents are strings: another string with the same
# meaning is an update of every role and policy there is.
in_aws('oidc-provider', iam_ref('OpenIDConnectProvider', 'my-ctp-oidc'),
       {'url': 'https://oidc.eks.eu-west-1.amazonaws.com/id/ABC123XYZ',
        'clientIdList': ['sts.amazonaws.com'],
        'thumbprintList': ['9e99a48a9960b14926bb7f3b02e22da2b0ab7280']})
in_aws('backup-irsa-role', iam_ref('Role', 'my-ctp-backup-irsa'),
       {'assumeRolePolicy':
        '{"Version": "2012-10-17", "Statement": [{"Effect": "Allow", '
        '"Principal": {"Federated": "arn:aws:iam::123456789012:oidc-provider/'
        'oidc.eks.eu-west-1.amazonaws.com/id/ABC123XYZ"}, '
        '"Action": "sts:AssumeRoleWithWebIdentity", '
        '"Condition": {"StringEquals": {"oidc.eks.eu-west-1.amazonaws.com/id/ABC123XYZ:sub": '
        '"system:serviceaccount:crossplane-system:upbound-controller-manager"}}}]}'})
in_aws('backup-s3-policy', iam_ref('Policy', 'my-ctp-backup-s3'),
       {'policy':
        '{"Version": "2012-10-17", "Statement": [{"Effect": "Allow", '
        '"Action": ["s3:ListBucket", "s3:GetObject", "s3:PutObject", "s3:DeleteObject"], '
        '"Resource": ["arn:aws:s3:::my-ctp-backups", "arn:aws:s3:::my-ctp-backups/*"]}]}'})
in_aws('backup-policy-attachment', iam_ref('RolePolicyAttachment', 'my-ctp-backup-attach'),
       {'roleRef': {'name': 'my-ctp-backup-irsa'},
        'policyArnSelector': {'matchControllerRef': True}},
       tagged=False)
in_cluster('backup-sa', 'my-ctp-backup-sa',
           {'apiVersion': 'v1',
            'kind': 'ServiceAccount',
            'metadata': {'name': 'upbound-controller-manager',
                         'namespace': 'crossplane-system',
                         'annotations': {'eks.amazonaws.com/role-arn':
                                         'arn:aws:iam::123456789012:role/my-ctp-backup-irsa'}}})
in_cluster('controller-restart', 'my-ctp-controller-restart',
           {'apiVersion': 'apps/v1',
            'kind': 'Deployment',
            'metadata': {'name': 'upbound-controller-manager',
                         'namespace': 'crossplane-system',
                         'annotations': {'kubectl.kubernetes.io/restartedAt': '{{ now }}'}}})

# The license, and the UXP features that need one.
in_cluster('uxp-license-secret', 'my-ctp-uxp-license-secret',
           {'apiVersion': 'v1',
            'kind': 'Secret',
            'metadata': {'name': 'uxp-license-my-ctp', 'namespace': 'crossplane-system'},
            'type': 'Opaque',
            'data': {}},
           references=[{'patchesFrom': {'apiVersion': 'v1',
                                        'kind': 'Secret',
                                        'name': 'uxp-license-my-ctp',
                                        'namespace': 'licenses',
                                        'fieldPath': 'data["license.json"]'},
                        'toFieldPath': 'data["license.json"]'}])
in_cluster('uxp-license', 'my-ctp-uxp-license',
           {'apiVersion': 'licensing.upbound.io/v1alpha1',
            'kind': 'License',
            'metadata': {'name': 'uxp'},
            'spec': {'secretRef': {'name': 'uxp-license-my-ctp',
                                   'namespace': 'crossplane-system'}}})
chart('vpa-release', 'my-ctp-vpa', 'vpa', 'https://charts.fairwinds.com/stable',
      {'namespace': 'kube-system', 'skipCreateNamespace': False, 'wait': True})
chart('metrics-server-release', 'my-ctp-metrics-server', 'metrics-server',
      'https://kubernetes-sigs.github.io/metrics-server/',
      {'namespace': 'kube-system', 'skipCreateNamespace': False, 'wait': True})
chart('knative-operator-release', 'my-ctp-knative-operator', 'knative-operator',
      'https://knative.github.io/operator',
      {'namespace': 'default', 'skipCreateNamespace': False, 'wait': True},
      policies=('Create', 'Observe'))
in_cluster('knative-serving-ns', 'my-ctp-knative-serving-ns',
           {'apiVersion': 'v1',
            'kind': 'Namespace',
            'metadata': {'name': 'knative-serving'}})
in_cluster('knative-serving-cr', 'my-ctp-knative-serving-cr',
           {'apiVersion': 'operator.knative.dev/v1beta1',
            'kind': 'KnativeServing',
            'metadata': {'name': 'knative-serving', 'namespace': 'knative-serving'},
            'spec': {'config': {'network': {'auto-tls': 'Enabled',
                                            'http-protocol': 'Redirected'}}}})
in_cluster('upbound-runtime-config', 'my-ctp-upbound-runtime-config',
           {'apiVersion': 'pkg.upbound.io/v1beta1',
            'kind': 'UpboundRuntimeConfig',
            'metadata': {'name': 'default'},
            'spec': {'capabilities': ['ProviderVPA']}})

# The AWS Load Balancer Controller. Its policy is the one published for its version.
in_aws('lb-controller-role', iam_ref('Role', 'my-ctp-lb-controller'),
       {'assumeRolePolicy':
        '{"Version": "2012-10-17", "Statement": [{"Effect": "Allow", '
        '"Principal": {"Service": "pods.eks.amazonaws.com"}, '
        '"Action": ["sts:AssumeRole", "sts:TagSession"]}]}'})
LB_CONTROLLER_POLICY = (
    '{"Version": "2012-10-17", "Statement": [{"Effect": "Allow", '
    '"Action": ["iam:CreateServiceLinkedRole"], "Resource": "*", '
    '"Condition": {"StringEquals": {"iam:AWSServiceName": "elasticloadbalancing.amazonaws.com"}}}, '
    '{"Effect": "Allow", "Action": ["ec2:DescribeAccountAttributes", "ec2:DescribeAddresses", '
    '"ec2:DescribeAvailabilityZones", "ec2:DescribeInternetGateways", "ec2:DescribeVpcs", '
    '"ec2:DescribeVpcPeeringConnections", "ec2:DescribeSubnets", "ec2:DescribeSecurityGroups", '
    '"ec2:DescribeInstances", "ec2:DescribeNetworkInterfaces", "ec2:DescribeTags", '
    '"ec2:GetCoipPoolUsage", "ec2:DescribeCoipPools", "ec2:GetSecurityGroupsForVpc", '
    '"ec2:DescribeIpamPools", "ec2:DescribeRouteTables", "elasticloadbalancing:DescribeLoadBalancers", '
    '"elasticloadbalancing:DescribeLoadBalancerAttributes", "elasticloadbalancing:DescribeListeners", '
    '"elasticloadbalancing:DescribeListenerCertificates", "elasticloadbalancing:DescribeSSLPolicies", '
    '"elasticloadbalancing:DescribeRules", "elasticloadbalancing:DescribeTargetGroups", '
    '"elasticloadbalancing:DescribeTargetGroupAttributes", "elasticloadbalancing:DescribeTargetHealth", '
    '"elasticloadbalancing:DescribeTags", "elasticloadbalancing:DescribeTrustStores", '
    '"elasticloadbalancing:DescribeListenerAttributes", '
    '"elasticloadbalancing:DescribeCapacityReservation"], "Resource": "*"}, '
    '{"Effect": "Allow", "Action": ["cognito-idp:DescribeUserPoolClient", "acm:ListCertificates", '
    '"acm:DescribeCertificate", "iam:ListServerCertificates", "iam:GetServerCertificate", '
    '"waf-regional:GetWebACL", "waf-regional:GetWebACLForResource", "waf-regional:AssociateWebACL", '
    '"waf-regional:DisassociateWebACL", "wafv2:GetWebACL", "wafv2:GetWebACLForResource", '
    '"wafv2:AssociateWebACL", "wafv2:DisassociateWebACL", "shield:GetSubscriptionState", '
    '"shield:DescribeProtection", "shield:CreateProtection", "shield:DeleteProtection"], '
    '"Resource": "*"}, '
    '{"Effect": "Allow", "Action": ["ec2:AuthorizeSecurityGroupIngress", '
    '"ec2:RevokeSecurityGroupIngress"], "Resource": "*"}, '
    '{"Effect": "Allow", "Action": ["ec2:CreateSecurityGroup"], "Resource": "*"}, '
    '{"Effect": "Allow", "Action": ["ec2:CreateTags"], "Resource": "arn:aws:ec2:*:*:security-group/*", '
    '"Condition": {"StringEquals": {"ec2:CreateAction": "CreateSecurityGroup"}, '
    '"Null": {"aws:RequestTag/elbv2.k8s.aws/cluster": "false"}}}, '
    '{"Effect": "Allow", "Action": ["ec2:CreateTags", "ec2:DeleteTags"], '
    '"Resource": "arn:aws:ec2:*:*:security-group/*", '
    '"Condition": {"Null": {"aws:RequestTag/elbv2.k8s.aws/cluster": "true", '
    '"aws:ResourceTag/elbv2.k8s.aws/cluster": "false"}}}, '
    '{"Effect": "Allow", "Action": ["ec2:AuthorizeSecurityGroupIngress", '
    '"ec2:RevokeSecurityGroupIngress", "ec2:DeleteSecurityGroup"], "Resource": "*", '
    '"Condition": {"Null": {"aws:ResourceTag/elbv2.k8s.aws/cluster": "false"}}}, '
    '{"Effect": "Allow", "Action": ["elasticloadbalancing:CreateLoadBalancer", '
    '"elasticloadbalancing:CreateTargetGroup"], "Resource": "*", '
    '"Condition": {"Null": {"aws:RequestTag/elbv2.k8s.aws/cluster": "false"}}}, '
    '{"Effect": "Allow", "Action": ["elasticloadbalancing:CreateListener", '
    '"elasticloadbalancing:DeleteListener", "elasticloadbalancing:CreateRule", '
    '"elasticloadbalancing:DeleteRule"], "Resource": "*"}, '
    '{"Effect": "Allow", "Action": ["elasticloadbalancing:AddTags", "elasticloadbalancing:RemoveTags"], '
    '"Resource": ["arn:aws:elasticloadbalancing:*:*:targetgroup/*/*", '
    '"arn:aws:elasticloadbalancing:*:*:loadbalancer/net/*/*", '
    '"arn:aws:elasticloadbalancing:*:*:loadbalancer/app/*/*"], '
    '"Condition": {"Null": {"aws:RequestTag/elbv2.k8s.aws/cluster": "true", '
    '"aws:ResourceTag/elbv2.k8s.aws/cluster": "false"}}}, '
    '{"Effect": "Allow", "Action": ["elasticloadbalancing:AddTags", "elasticloadbalancing:RemoveTags"], '
    '"Resource": ["arn:aws:elasticloadbalancing:*:*:listener/net/*/*/*", '
    '"arn:aws:elasticloadbalancing:*:*:listener/app/*/*/*", '
    '"arn:aws:elasticloadbalancing:*:*:listener-rule/net/*/*/*", '
    '"arn:aws:elasticloadbalancing:*:*:listener-rule/app/*/*/*"]}, '
    '{"Effect": "Allow", "Action": ["elasticloadbalancing:ModifyLoadBalancerAttributes", '
    '"elasticloadbalancing:SetIpAddressType", "elasticloadbalancing:SetSecurityGroups", '
    '"elasticloadbalancing:SetSubnets", "elasticloadbalancing:DeleteLoadBalancer", '
    '"elasticloadbalancing:ModifyTargetGroup", "elasticloadbalancing:ModifyTargetGroupAttributes", '
    '"elasticloadbalancing:DeleteTargetGroup", "elasticloadbalancing:ModifyListenerAttributes", '
    '"elasticloadbalancing:ModifyCapacityReservation", "elasticloadbalancing:ModifyIpPools"], '
    '"Resource": "*", "Condition": {"Null": {"aws:ResourceTag/elbv2.k8s.aws/cluster": "false"}}}, '
    '{"Effect": "Allow", "Action": ["elasticloadbalancing:AddTags"], '
    '"Resource": ["arn:aws:elasticloadbalancing:*:*:targetgroup/*/*", '
    '"arn:aws:elasticloadbalancing:*:*:loadbalancer/net/*/*", '
    '"arn:aws:elasticloadbalancing:*:*:loadbalancer/app/*/*"], '
    '"Condition": {"StringEquals": {"elasticloadbalancing:CreateAction": ["CreateTargetGroup", '
    '"CreateLoadBalancer"]}, "Null": {"aws:RequestTag/elbv2.k8s.aws/cluster": "false"}}}, '
    '{"Effect": "Allow", "Action": ["elasticloadbalancing:RegisterTargets", '
    '"elasticloadbalancing:DeregisterTargets"], '
    '"Resource": "arn:aws:elasticloadbalancing:*:*:targetgroup/*/*"}, '
    '{"Effect": "Allow", "Action": ["elasticloadbalancing:SetWebAcl", '
    '"elasticloadbalancing:ModifyListener", "elasticloadbalancing:AddListenerCertificates", '
    '"elasticloadbalancing:RemoveListenerCertificates", "elasticloadbalancing:ModifyRule", '
    '"elasticloadbalancing:SetRulePriorities"], "Resource": "*"}]}')
in_aws('lb-controller-policy', iam_ref('Policy', 'my-ctp-lb-controller'),
       {'policy': LB_CONTROLLER_POLICY})
in_aws('lb-controller-attach', iam_ref('RolePolicyAttachment', 'my-ctp-lb-controller-attach'),
       {'roleRef': {'name': 'my-ctp-lb-controller'},
        'policyArnRef': {'name': 'my-ctp-lb-controller'}},
       tagged=False)
PIA = ('eks.aws.m.upbound.io/v1beta1', 'PodIdentityAssociation', 'my-ctp-lb-controller-pia')
in_aws('lb-controller-pia', PIA,
       {'region': 'eu-west-1',
        'clusterName': 'my-ctp-cluster',
        'namespace': 'kube-system',
        'serviceAccount': 'aws-load-balancer-controller',
        'roleArn': 'arn:aws:iam::123456789012:role/my-ctp-lb-controller'})
chart('lb-controller-release', 'my-ctp-lb-controller', 'aws-load-balancer-controller',
      'https://aws.github.io/eks-charts',
      {'namespace': 'kube-system',
       'skipCreateNamespace': True,
       'wait': True,
       'values': {'clusterName': 'my-ctp-cluster',
                  'region': 'eu-west-1',
                  'vpcId': 'vpc-0abc123',
                  'enableServiceMutatorWebhook': False,
                  'serviceAccount': {'name': 'aws-load-balancer-controller'},
                  # No pods before the association is Ready.
                  'replicaCount': 0}})

# Envoy Gateway.
NLB_ANNOTATIONS = {
    'service.beta.kubernetes.io/aws-load-balancer-type': 'external',
    'service.beta.kubernetes.io/aws-load-balancer-nlb-target-type': 'instance',
    'service.beta.kubernetes.io/aws-load-balancer-scheme': 'internet-facing',
    'service.beta.kubernetes.io/aws-load-balancer-attributes':
        'load_balancing.cross_zone.enabled=true',
}
chart('envoy-gateway-release', 'my-ctp-envoy-gateway', 'gateway-helm',
      'oci://docker.io/envoyproxy',
      {'namespace': 'envoy-gateway-system', 'skipCreateNamespace': False, 'wait': True})
in_cluster('envoy-proxy-config', 'my-ctp-envoy-proxy-config',
           {'apiVersion': 'gateway.envoyproxy.io/v1alpha1',
            'kind': 'EnvoyProxy',
            'metadata': {'name': 'eg-proxy', 'namespace': 'envoy-gateway-system'},
            'spec': {'provider': {'type': 'Kubernetes',
                                  'kubernetes': {'envoyService': {
                                      'type': 'LoadBalancer',
                                      'annotations': NLB_ANNOTATIONS}}}}})
in_cluster('gateway-class', 'my-ctp-gateway-class',
           {'apiVersion': 'gateway.networking.k8s.io/v1',
            'kind': 'GatewayClass',
            'metadata': {'name': 'eg'},
            'spec': {'controllerName': 'gateway.envoyproxy.io/gatewayclass-controller',
                     'parametersRef': {'group': 'gateway.envoyproxy.io',
                                       'kind': 'EnvoyProxy',
                                       'name': 'eg-proxy',
                                       'namespace': 'envoy-gateway-system'}}})

# k8gb: one Elastic IP per public subnet, all of them on CoreDNS's load balancer.
for i in range(3):
    in_aws(f'k8gb-eip-{i}', eip_ref(i), {'domain': 'vpc', 'region': 'eu-west-1'})
chart('k8gb-release', 'my-ctp-k8gb', 'k8gb', 'https://www.k8gb.io',
      {'namespace': 'k8gb',
       'skipCreateNamespace': False,
       'wait': False,
       'values': {
           'k8gb': {'deployCrds': True,
                    'deployRbac': True,
                    'clusterGeoTag': 'eu-one',
                    'extGslbClustersGeoTags': '',
                    'dnsZones': [{'loadBalancedZone': 'gslb.apps.example.org',
                                  'parentZone': 'example.org'}],
                    'edgeDNSServers': ['1.1.1.1']},
           'extdns': {'enabled': False},
           'coredns': {'serviceType': 'LoadBalancer',
                       'service': {'annotations': {
                           **NLB_ANNOTATIONS,
                           'service.beta.kubernetes.io/aws-load-balancer-enable-tcp-udp-listener':
                               'true',
                           'service.beta.kubernetes.io/aws-load-balancer-eip-allocations':
                               'eipalloc-000,eipalloc-001,eipalloc-002'}}}}},
      external_name='k8gb', rollbackLimit=3)
in_cluster('k8gb-coredns-observe', 'my-ctp-k8gb-coredns',
           {'apiVersion': 'v1',
            'kind': 'Service',
            'metadata': {'name': 'k8gb-coredns', 'namespace': 'k8gb'}},
           policies=('Observe', 'Delete'))
in_cluster('k8gb-zone-delegation-observe', 'my-ctp-k8gb-zone-delegation',
           {'apiVersion': 'v1',
            'kind': 'ConfigMap',
            'metadata': {'name': 'k8gb-zone-delegation', 'namespace': 'k8gb'}},
           policies=('Observe',),
           readiness={'policy': 'DeriveFromCelQuery',
                      'celQuery': 'has(object.data) && size(object.data) > 0'})
in_cluster('k8gb-bootstrap-nudge', 'my-ctp-k8gb-bootstrap-nudge',
           {'apiVersion': 'v1',
            'kind': 'Service',
            'metadata': {'name': 'k8gb-bootstrap-nudge',
                         'namespace': 'default',
                         'labels': {'app.kubernetes.io/name': 'coredns'},
                         'annotations': {'upbound.io/k8gb-bootstrap': 'idle'}},
            'spec': {'clusterIP': 'None'}})

# Argo CD.
chart('argocd-release', 'my-ctp-argocd', 'argo-cd', 'https://argoproj.github.io/argo-helm',
      {'namespace': 'argocd',
       'skipCreateNamespace': False,
       'wait': True,
       'values': {'configs': {'params': {'server.insecure': True}}}},
      external_name='argocd')
in_cluster('argocd-gateway', 'my-ctp-argocd-gateway',
           {'apiVersion': 'gateway.networking.k8s.io/v1',
            'kind': 'Gateway',
            'metadata': {'name': 'argocd', 'namespace': 'argocd'},
            'spec': {'gatewayClassName': 'eg',
                     'listeners': [{'name': 'https',
                                    'protocol': 'HTTPS',
                                    'port': 443,
                                    'hostname': 'argocd.example.org',
                                    'allowedRoutes': {'namespaces': {'from': 'Same'}},
                                    'tls': {'mode': 'Terminate',
                                            'certificateRefs': [
                                                {'name': 'argocd-server-tls'}]}}]}})
in_cluster('argocd-httproute', 'my-ctp-argocd-httproute',
           {'apiVersion': 'gateway.networking.k8s.io/v1',
            'kind': 'HTTPRoute',
            'metadata': {'name': 'argocd-server', 'namespace': 'argocd'},
            'spec': {'parentRefs': [{'name': 'argocd', 'sectionName': 'https'}],
                     'hostnames': ['argocd.example.org'],
                     'rules': [{'backendRefs': [{'name': 'argocd-server', 'port': 80}]}]}})
in_cluster('argocd-gateway-service', 'my-ctp-argocd-gateway-service',
           {'apiVersion': 'v1',
            'kind': 'Service',
            'metadata': {'name': 'envoy-argocd-argocd-fc5d87d6',
                         'namespace': 'envoy-gateway-system'}},
           policies=('Observe', 'Delete'))
in_cluster('argocd-issuer', 'my-ctp-argocd-issuer',
           {'apiVersion': 'cert-manager.io/v1',
            'kind': 'ClusterIssuer',
            'metadata': {'name': 'argocd-selfsigned'},
            'spec': {'selfSigned': {}}})
in_cluster('argocd-cert', 'my-ctp-argocd-cert',
           {'apiVersion': 'cert-manager.io/v1',
            'kind': 'Certificate',
            'metadata': {'name': 'argocd-server-cert', 'namespace': 'argocd'},
            'spec': {'secretName': 'argocd-server-tls',
                     'dnsNames': ['argocd.example.org'],
                     'issuerRef': {'name': 'argocd-selfsigned', 'kind': 'ClusterIssuer'}}})
in_cluster('argocd-app', 'my-ctp-argocd-app',
           {'apiVersion': 'argoproj.io/v1alpha1',
            'kind': 'Application',
            'metadata': {'name': 'root', 'namespace': 'argocd'},
            'spec': {'project': 'default',
                     'source': {'repoURL': 'https://git.example.org/apps',
                                'path': '.',
                                'targetRevision': 'HEAD'},
                     'destination': {'server': 'https://kubernetes.default.svc',
                                     'namespace': 'default'},
                     'syncPolicy': {'automated': {'prune': True, 'selfHeal': True}}}})

# The order of deletion. Nothing in the cluster outlives it, and it doesn't outlive the network.
UXP = release_ref('my-ctp-uxp')
LB_CONTROLLER = release_ref('my-ctp-lb-controller')
ENVOY_GATEWAY = release_ref('my-ctp-envoy-gateway')
K8GB = release_ref('my-ctp-k8gb')
COREDNS = object_ref('my-ctp-k8gb-coredns')
ARGOCD_GATEWAY = object_ref('my-ctp-argocd-gateway')

usage('usage-eks-network', NETWORK, EKS,
      'EKS cluster must be fully deleted before VPC/subnets are removed')
usage('usage-release-eks', EKS, UXP,
      'UXP Helm Release must finish uninstalling before the EKS cluster is deleted')
usage('usage-lbcontroller-eks', EKS, LB_CONTROLLER,
      'AWS Load Balancer Controller Release must finish uninstalling before the EKS cluster is '
      'deleted')
usage('usage-envoy-gateway-eks', EKS, ENVOY_GATEWAY,
      'Envoy Gateway Release must finish uninstalling before the EKS cluster is deleted')
usage('usage-envoy-proxy-config-eks', EKS, object_ref('my-ctp-envoy-proxy-config'),
      'Envoy Gateway envoy-proxy-config Object must be removed before the EKS cluster is deleted')
usage('usage-gateway-class-eks', EKS, object_ref('my-ctp-gateway-class'),
      'Envoy Gateway gateway-class Object must be removed before the EKS cluster is deleted')
usage('usage-k8gb-eks', EKS, K8GB,
      'k8gb Release must finish uninstalling before the EKS cluster is deleted')
usage('usage-k8gb-coredns-eks', EKS, COREDNS,
      'k8gb CoreDNS observe Object must be removed before the EKS cluster is deleted')
usage('usage-k8gb-zone-delegation-eks', EKS, object_ref('my-ctp-k8gb-zone-delegation'),
      'k8gb zone ConfigMap observe Object must be removed before the EKS cluster is deleted')
usage('usage-k8gb-bootstrap-nudge-eks', EKS, object_ref('my-ctp-k8gb-bootstrap-nudge'),
      'k8gb bootstrap nudge Object must be removed before the EKS cluster is deleted')
usage('usage-argocd-eks', EKS, release_ref('my-ctp-argocd'),
      'ArgoCD Release must finish uninstalling before the EKS cluster is deleted')
usage('usage-argocd-issuer-eks', EKS, object_ref('my-ctp-argocd-issuer'),
      'ArgoCD argocd-issuer Object must be removed before the EKS cluster is deleted')
usage('usage-argocd-cert-eks', EKS, object_ref('my-ctp-argocd-cert'),
      'ArgoCD argocd-cert Object must be removed before the EKS cluster is deleted')
usage('usage-argocd-gateway-eks', EKS, ARGOCD_GATEWAY,
      'ArgoCD argocd-gateway Object must be removed before the EKS cluster is deleted')
usage('usage-argocd-httproute-eks', EKS, object_ref('my-ctp-argocd-httproute'),
      'ArgoCD argocd-httproute Object must be removed before the EKS cluster is deleted')
usage('usage-argocd-app-eks', EKS, object_ref('my-ctp-argocd-app'),
      'ArgoCD argocd-app Object must be removed before the EKS cluster is deleted')

# The load balancer controller outlives all that owns a load balancer, and its own access to
# AWS outlives it.
usage('usage-lb-controller-pia-release', PIA, LB_CONTROLLER,
      'AWS Load Balancer Controller needs its PodIdentityAssociation until it has deleted its '
      'load balancers')
usage('usage-lb-controller-attach-release',
      iam_ref('RolePolicyAttachment', 'my-ctp-lb-controller-attach'), LB_CONTROLLER,
      'AWS Load Balancer Controller needs its RolePolicyAttachment until it has deleted its '
      'load balancers')
usage('usage-lb-controller-role-release', iam_ref('Role', 'my-ctp-lb-controller'), LB_CONTROLLER,
      'AWS Load Balancer Controller needs its Role until it has deleted its load balancers')
usage('usage-lb-controller-policy-release', iam_ref('Policy', 'my-ctp-lb-controller'),
      LB_CONTROLLER,
      'AWS Load Balancer Controller needs its Policy until it has deleted its load balancers')
usage('usage-lbcontroller-envoy-gateway', LB_CONTROLLER, ENVOY_GATEWAY,
      'AWS Load Balancer Controller must outlive Envoy Gateway so it deletes the Envoy proxy NLB')
usage('usage-lbcontroller-k8gb', LB_CONTROLLER, K8GB,
      'AWS Load Balancer Controller must outlive the k8gb Release so it deletes the CoreDNS NLB '
      '(and frees its EIPs) before the controller is removed',
      of_namespace=False)
usage('usage-lbcontroller-k8gb-coredns', LB_CONTROLLER, COREDNS,
      'AWS Load Balancer Controller must outlive the k8gb CoreDNS Service so it deletes its NLB')
usage('usage-lbcontroller-argocd-gateway-service', LB_CONTROLLER,
      object_ref('my-ctp-argocd-gateway-service'),
      "AWS Load Balancer Controller must outlive the ArgoCD Gateway's Envoy proxy Service so it "
      'deletes its NLB')
for i in range(3):
    usage(f'usage-k8gb-eip-{i}-release', eip_ref(i), K8GB,
          'CoreDNS Elastic IP must be released only after the k8gb Release (and its NLB) is gone')
    usage(f'usage-k8gb-eip-{i}-coredns', eip_ref(i), COREDNS,
          'CoreDNS Elastic IP must be released only after the CoreDNS Service (and its NLB) is '
          'gone')

# Envoy Gateway finalizes what it is configured by, and Argo CD's Gateway goes before that.
usage('usage-envoy-gateway-gateway-class', ENVOY_GATEWAY, object_ref('my-ctp-gateway-class'),
      'Envoy Gateway must outlive its gateway-class Object so it can finalize it')
usage('usage-envoy-gateway-envoy-proxy-config', ENVOY_GATEWAY,
      object_ref('my-ctp-envoy-proxy-config'),
      'Envoy Gateway must outlive its envoy-proxy-config Object so it can finalize it')
usage('usage-gateway-class-argocd-gateway', object_ref('my-ctp-gateway-class'), ARGOCD_GATEWAY,
      'The ArgoCD Gateway must be removed before its gateway-class Object')
usage('usage-envoy-proxy-config-argocd-gateway', object_ref('my-ctp-envoy-proxy-config'),
      ARGOCD_GATEWAY,
      'The ArgoCD Gateway must be removed before its envoy-proxy-config Object')
usage('usage-argocd-gateway-service-argocd-gateway', object_ref('my-ctp-argocd-gateway-service'),
      ARGOCD_GATEWAY,
      'The ArgoCD Gateway must be removed before its argocd-gateway-service Object')

assert len(RESOURCES) == 81, len(RESOURCES)

# --- What is observed ---

CLUSTER = {'status': {'eks': {
    'clusterArn': 'arn:aws:eks:eu-west-1:123456789012:cluster/my-ctp-cluster',
    'oidcIssuerUrl': 'https://oidc.eks.eu-west-1.amazonaws.com/id/ABC123XYZ',
    'nodeGroup': {'instanceType': 'm6i.large'}}}}
DEPLOYED = {'status': {'atProvider': {'state': 'deployed'}}}
READY_CONDITION = {'type': 'Ready', 'status': 'True'}
SYNCED_CONDITION = {'type': 'Synced', 'status': 'True'}

# What the function reads from observed resources, by composition-resource-name.
READ = {
    'network': {'status': {'vpcId': 'vpc-0abc123'}},
    'eks-cluster': CLUSTER,
    'k8gb-eip-0': {'status': {'atProvider': {'allocationId': 'eipalloc-000',
                                             'publicIp': '52.0.0.1'}}},
    'k8gb-eip-1': {'status': {'atProvider': {'allocationId': 'eipalloc-001',
                                             'publicIp': '52.0.0.2'}}},
    'k8gb-eip-2': {'status': {'atProvider': {'allocationId': 'eipalloc-002',
                                             'publicIp': '52.0.0.3'}}},
    **{key: DEPLOYED for key, res in RESOURCES.items() if res['kind'] == 'Release'},
    'knative-serving-cr': {'status': {'atProvider': {'manifest': {'status': {
        'conditions': [READY_CONDITION]}}}}},
    'k8gb-coredns-observe': {'status': {'atProvider': {'manifest': {'status': {
        'loadBalancer': {'ingress': [
            {'hostname': 'k8gb-nlb-abc123.elb.eu-west-1.amazonaws.com'}]}}}}}},
    'k8gb-zone-delegation-observe': {'status': {'atProvider': {'manifest': {
        'kind': 'ConfigMap', 'data': {'gslb.conf': 'gslb.apps.example.org:5353 {}'}}}}},
    'backup-schedule': {'status': {'atProvider': {'manifest': {'status': {
        'lastBackup': '2026-05-04T04:00:00Z'}}}}},
}

# The AWS identifiers the function keeps on what it can import. Every other resource with an
# external name of its own (the roles, the policies) gets none from the function.
KEPT_EXTERNAL_NAMES = {
    'k8gb-eip-0': 'eipalloc-000',
    'k8gb-eip-1': 'eipalloc-001',
    'k8gb-eip-2': 'eipalloc-002',
    'lb-controller-pia': 'a-0123456789',
    'lb-controller-attach': 'my-ctp-lb-controller/arn:aws:iam::123456789012:policy/lb',
    'backup-policy-attachment': 'my-ctp-backup-irsa/arn:aws:iam::123456789012:policy/s3',
    'oidc-provider': 'arn:aws:iam::123456789012:oidc-provider/'
                     'oidc.eks.eu-west-1.amazonaws.com/id/ABC123XYZ',
}


def observed(key, conditions=(), external_name=None, **state):
    """The resource as Crossplane reads it back. Without name and namespace it would be
    ignored."""
    res = RESOURCES[key]
    annotations = {RESOURCE_NAME: key}
    if external_name:
        annotations[EXTERNAL_NAME] = external_name
    status = deepcopy((state or READ.get(key, {'status': {}}))['status'])
    if conditions:
        status['conditions'] = [deepcopy(c) for c in conditions]
    return {'apiVersion': res['apiVersion'],
            'kind': res['kind'],
            'metadata': {'name': res['metadata']['name'],
                         'namespace': NAMESPACE,
                         'annotations': annotations},
            'status': status}


def settled(closed=None, **state):
    """Everything is there, synced and ready, except for the resource `closed`."""
    not_ready = {'type': 'Ready', 'status': 'False'}
    return [observed(key, (not_ready, SYNCED_CONDITION), **state) if key == closed else
            observed(key, (READY_CONDITION, SYNCED_CONDITION),
                     KEPT_EXTERNAL_NAMES.get(key, 'some-aws-id'
                                             if res['apiVersion'].startswith('iam.') else None))
            for key, res in RESOURCES.items()]


# --- What is expected ---

def expected(key, *path, ready=False, annotations=None):
    """The whole resource. `path` replaces parts of its spec: ('a.b', value), ..."""
    res = deepcopy(RESOURCES[key])
    names = {**res['metadata']['annotations'], **(annotations or {})}
    if ready:
        names[READY] = 'True'
    for dotted, value in path:
        *parents, last = dotted.split('.')
        node = res['spec']
        for parent in parents:
            node = node[parent]
        node[last] = value
    return {'apiVersion': res['apiVersion'],
            'kind': res['kind'],
            'metadata': metadata(res['metadata']['name'], NAMESPACE, names),
            'spec': exact(res['spec'])}


def composes(keys, ready, status=None):
    """The XR composes exactly these resources, and is Ready or not."""
    refs = [(RESOURCES[key]['apiVersion'], RESOURCES[key]['kind'],
             RESOURCES[key]['metadata']['name']) for key in keys]
    return {'apiVersion': 'aws.platform.upbound.io/v1alpha1',
            'kind': 'ControlPlane',
            'metadata': {'name': 'my-xr', 'namespace': NAMESPACE},
            'spec': {'crossplane': {'resourceRefs': resource_refs(refs)}},
            'status': {"(conditions[?type == 'Ready'] | [0].status)": ready,
                       'controlplane': status or {}}}


def without(*keys):
    missing = set(keys) - set(RESOURCES)
    assert not missing, missing
    return [key for key in RESOURCES if key not in keys]


def case(name, observed_resources, assert_resources, **parameters):
    return {'name': name,
            'spec': {'compositionPath': 'apis/ctp/composition.yaml',
                     'xrdPath': 'apis/ctp/definition.yaml',
                     'validate': True,
                     'timeoutSeconds': 60,
                     'xr': {'apiVersion': 'aws.platform.upbound.io/v1alpha1',
                            'kind': 'ControlPlane',
                            'metadata': {'name': 'my-xr', 'namespace': NAMESPACE},
                            'spec': {'parameters': deepcopy({**PARAMETERS, **parameters})}},
                     'observedResources': observed_resources,
                     'assertResources': assert_resources}}


# The first render. These wait for the cluster, a release, the license or the Elastic IPs.
BEHIND_UXP = ('oidc-provider', 'backup-irsa-role', 'backup-s3-policy',
              'backup-policy-attachment', 'backup-sa', 'controller-restart', 'backup-restore')
BEHIND_ENVOY_GATEWAY = ('envoy-proxy-config', 'gateway-class', 'argocd-gateway',
                        'argocd-httproute', 'argocd-gateway-service')
BEHIND_CERT_MANAGER = ('argocd-issuer', 'argocd-cert', 'knative-serving-ns',
                       'knative-serving-cr')
BEHIND_ARGOCD = ('argocd-app',)
BEHIND_LICENSE = ('vpa-release', 'metrics-server-release', 'knative-operator-release',
                  'knative-serving-ns', 'knative-serving-cr')
AT_FIRST = without(*BEHIND_UXP, *BEHIND_ENVOY_GATEWAY, *BEHIND_CERT_MANAGER, *BEHIND_ARGOCD,
                   *BEHIND_LICENSE, 'lb-controller-pia', 'lb-controller-release', 'k8gb-release',
                   'upbound-runtime-config')

# managementMode Provision never deletes. It reaches everything with an external resource but
# the Objects that only watch, and the two sub-XRs.
NO_DELETE = ['Observe', 'Create', 'Update', 'LateInitialize']


def provisioned(key):
    res = RESOURCES[key]
    if res['kind'] == 'Usage':
        policies = None
    elif key in ('k8gb-coredns-observe', 'k8gb-zone-delegation-observe'):
        policies = {'managementPolicies': ['Observe']}
    elif key in ('network', 'eks-cluster'):
        policies = {'parameters': {'managementPolicies': NO_DELETE}}
    else:
        policies = {'managementPolicies': NO_DELETE}
    out = {'apiVersion': res['apiVersion'],
           'kind': res['kind'],
           'metadata': metadata(res['metadata']['name'], NAMESPACE,
                                res['metadata']['annotations'])}
    if policies:
        out['spec'] = policies
    return out


# What opens the gates. The rest isn't observed, so that the names below are the function's.
GATES = ('network', 'eks-cluster', 'uxp-release', 'certmanager-release', 'envoy-gateway-release',
         'argocd-release', 'vpa-release', 'knative-operator-release',
         'k8gb-eip-0', 'k8gb-eip-1', 'k8gb-eip-2')
MARKED_READY = ('uxp-release', 'certmanager-release', 'envoy-gateway-release', 'argocd-release',
                'knative-operator-release', 'k8gb-release', 'lb-controller-release')

NS_NAME = 'gslb-ns-eu-one-gslb-apps.example.org'
SETTLED_STATUS = {
    'created': '',
    'uxp': {'version': '2.3.0-up.2', 'ready': True},
    'backup': {'enabled': 'yes',
               'bucketArn': 'arn:aws:s3:::my-ctp-backups',
               'roleArn': 'arn:aws:iam::123456789012:role/my-ctp-backup-irsa',
               'lastBackupTime': '2026-05-04T04:00:00Z'},
    'resources': {'total': 81, 'synced': 81, 'ready': 81, 'syncedAndReady': 81},
    'nodes': {'instanceType': 'm6i.large', 'currentInstanceType': 'm6i.large'},
    'license': {'secretRef': {'name': 'uxp-license-my-ctp', 'namespace': 'licenses'}},
    'providerVerticalPodAutoscaling': {'enabled': 'yes'},
    'knative': {'enabled': 'yes'},
    'k8gb': {'enabled': 'yes',
             'nsName': NS_NAME,
             'coreDNSEndpoint': 'k8gb-nlb-abc123.elb.eu-west-1.amazonaws.com',
             'glueAddresses': ['52.0.0.1', '52.0.0.2', '52.0.0.3'],
             'delegationRecord': f'gslb.apps.example.org. NS {NS_NAME}.\n'
                                 f'{NS_NAME}. A 52.0.0.1\n'
                                 f'{NS_NAME}. A 52.0.0.2\n'
                                 f'{NS_NAME}. A 52.0.0.3'},
    'conditions': [{'type': 'Ready',
                    'status': 'True',
                    'reason': 'Available',
                    'message': 'Control plane is ready'}],
}

UXP_ARGS = 'forProvider.values.upbound.manager'
METERING = RESOURCES['uxp-release']['spec']['forProvider']['values']['upbound']['manager'][
    'metering']


def gate_closed(name, key, behind, assert_resources, **state):
    """Settled, then `key` fails. Resources that exist drop out of the render, which deletes
    them."""
    return case(name, settled(key, **state), [
        composes(without(*behind), 'False', {
            'resources': {'total': 81, 'synced': 81, 'ready': 80, 'syncedAndReady': 80},
            'uxp': {'version': '2.3.0-up.2', 'ready': key != 'uxp-release'},
            'conditions': [{'type': 'Ready',
                            'status': 'False',
                            'reason': 'Creating',
                            'message': 'Waiting for resources: 80/81 ready'}]}),
        *assert_resources])


def release_failed(name, key, behind, *assert_resources):
    return gate_closed(name, key, behind, [expected_without_ready(key), *assert_resources],
                       status={'atProvider': {'state': 'failed'}})


def expected_without_ready(key):
    """A release that isn't deployed isn't marked ready."""
    res = RESOURCES[key]
    return {'apiVersion': res['apiVersion'],
            'kind': res['kind'],
            'metadata': metadata(res['metadata']['name'], NAMESPACE,
                                 res['metadata']['annotations'])}


CASES = [
    case('full-first-render', [],
         [composes(AT_FIRST, 'False'), *(provisioned(key) for key in AT_FIRST)],
         managementMode='Provision'),

    # Every resource, whole. Knative Serving isn't there yet, so UXP doesn't use it.
    case('full-gates-open',
         [*(observed(key) for key in GATES), observed('uxp-license', (READY_CONDITION,))],
         [composes(RESOURCES, 'False'),
          *(expected(key, ready=key in MARKED_READY and key in GATES) for key in RESOURCES)]),

    # What changes once all is there, and the whole status.
    case('full-settled', settled(),
         [composes(RESOURCES, 'True', exact(SETTLED_STATUS)),
          expected('uxp-release',
                   (UXP_ARGS + '.args', ['--enable-provider-vpa', '--enable-knative-runtime']),
                   ready=True),
          expected('upbound-runtime-config',
                   ('forProvider.manifest.spec.capabilities',
                    ['ProviderVPA', 'FunctionKnativeRuntime'])),
          expected('lb-controller-release', ('forProvider.values.replicaCount', 2), ready=True),
          expected('k8gb-release', ready=True),
          *(expected(key, annotations={EXTERNAL_NAME: name})
            for key, name in KEPT_EXTERNAL_NAMES.items()),
          *(expected(key) for key in ('backup-irsa-role', 'backup-s3-policy',
                                      'lb-controller-role', 'lb-controller-policy'))]),

    release_failed('full-uxp-failed', 'uxp-release', BEHIND_UXP),
    release_failed('full-envoy-gateway-failed', 'envoy-gateway-release', BEHIND_ENVOY_GATEWAY),
    release_failed('full-cert-manager-failed', 'certmanager-release', BEHIND_CERT_MANAGER,
                   expected('uxp-release', ready=True),
                   expected('upbound-runtime-config')),
    release_failed('full-argocd-failed', 'argocd-release', BEHIND_ARGOCD),
    # UXP loses the arguments of the licensed features, but its configuration keeps them.
    gate_closed('full-license-not-ready', 'uxp-license', BEHIND_LICENSE,
                [expected('uxp-release', (UXP_ARGS, {'metering': METERING}), ready=True),
                 expected('upbound-runtime-config',
                          ('forProvider.manifest.spec.capabilities',
                           ['ProviderVPA', 'FunctionKnativeRuntime']))]),
]
