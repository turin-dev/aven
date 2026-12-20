{{- define "aven-kubernetes-agent.name" -}}
{{- default .Chart.Name .Values.nameOverride | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{- define "aven-kubernetes-agent.fullname" -}}
{{- if .Values.fullnameOverride -}}
{{- .Values.fullnameOverride | trunc 50 | trimSuffix "-" -}}
{{- else -}}
{{- $name := default .Chart.Name .Values.nameOverride -}}
{{- $base := printf "%s-%s-%s" .Release.Namespace .Release.Name $name -}}
{{- /* Keep at most 50 characters so derived names ("-proxy-config", "-credentials", ...) stay within 63 without truncation collisions. */ -}}
{{- printf "%s-%s" ($base | trunc 41 | trimSuffix "-") ($base | sha256sum | trunc 8) -}}
{{- end -}}
{{- end -}}

{{- define "aven-kubernetes-agent.labels" -}}
app.kubernetes.io/name: {{ include "aven-kubernetes-agent.name" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
helm.sh/chart: {{ .Chart.Name }}-{{ .Chart.Version | replace "+" "_" }}
{{- end -}}

{{- define "aven-kubernetes-agent.serviceAccountName" -}}
{{- if .Values.serviceAccount.create -}}
{{- default (include "aven-kubernetes-agent.fullname" .) .Values.serviceAccount.name -}}
{{- else -}}
{{- required "serviceAccount.name is required when serviceAccount.create is false" .Values.serviceAccount.name -}}
{{- end -}}
{{- end -}}

{{- define "aven-kubernetes-agent.image" -}}
{{- $tag := default .Chart.AppVersion .Values.image.tag -}}
{{- printf "%s:%s" .Values.image.repository $tag -}}
{{- end -}}

{{- define "aven-kubernetes-agent.credentialsName" -}}
{{- printf "%s-credentials" (include "aven-kubernetes-agent.fullname" .) | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{- define "aven-kubernetes-agent.proxyDataName" -}}
{{- printf "%s-proxy-data" (include "aven-kubernetes-agent.fullname" .) | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{- define "aven-kubernetes-agent.proxyConfigName" -}}
{{- printf "%s-proxy-config" (include "aven-kubernetes-agent.fullname" .) | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{- define "aven-kubernetes-agent.privateDNSName" -}}
{{- printf "%s-dns" (include "aven-kubernetes-agent.fullname" .) | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{- define "aven-kubernetes-agent.tcpServiceName" -}}
{{- $base := include "aven-kubernetes-agent.fullname" . -}}
{{- printf "%s-%s-tcp" ($base | trunc 50 | trimSuffix "-") ($base | sha256sum | trunc 8) -}}
{{- end -}}

{{- define "aven-kubernetes-agent.capacityName" -}}
{{- printf "%s-capacity" (include "aven-kubernetes-agent.fullname" .) | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{- define "aven-kubernetes-agent.kubeletStatsName" -}}
{{- printf "%s-kubelet-stats" (include "aven-kubernetes-agent.fullname" .) | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{- define "aven-kubernetes-agent.buildkitName" -}}
{{- printf "%s-buildkit" (include "aven-kubernetes-agent.fullname" .) | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{- /* BuildKit Pods get their own name label so the controller's selectors never match them. */ -}}
{{- define "aven-kubernetes-agent.buildkitSelector" -}}
app.kubernetes.io/name: aven-buildkit
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end -}}

{{- /* Data-plane workloads, called with (dict "root" $ "role" "ingress"). Names stay within 50 characters so StatefulSet revision labels fit. */ -}}
{{- define "aven-kubernetes-agent.dataPlaneName" -}}
{{- $base := include "aven-kubernetes-agent.fullname" .root -}}
{{- printf "%s-%s-%s" ($base | trunc 33 | trimSuffix "-") ($base | sha256sum | trunc 8) .role -}}
{{- end -}}

{{- /* Data-plane Pods get their own name label so the controller's selectors never match them. */ -}}
{{- define "aven-kubernetes-agent.dataPlaneSelector" -}}
app.kubernetes.io/name: aven-{{ .role }}
app.kubernetes.io/instance: {{ .root.Release.Name }}
aven.dev/data-plane: {{ .role }}
{{- end -}}

{{- define "aven-kubernetes-agent.dataPlaneServiceAccountName" -}}
{{- if .Values.serviceAccount.create -}}
{{- printf "%s-data-plane" (include "aven-kubernetes-agent.fullname" .) -}}
{{- else -}}
{{- default (required "serviceAccount.name is required when serviceAccount.create is false" .Values.serviceAccount.name) .Values.serviceAccount.dataPlaneName -}}
{{- end -}}
{{- end -}}

{{- /* Environment shared by the data-plane containers. */ -}}
{{- define "aven-kubernetes-agent.dataPlaneEnv" -}}
- name: AVEN_K8S_DATA_PLANE
  value: {{ .role | quote }}
- name: AVEN_K8S_RELEASE
  value: {{ .root.Release.Name | quote }}
- name: AVEN_AGENT_NAMESPACE
  valueFrom:
    fieldRef:
      fieldPath: metadata.namespace
- name: AVEN_AGENT_POD_NAME
  valueFrom:
    fieldRef:
      fieldPath: metadata.name
{{- include "aven-kubernetes-agent.projectNamespaceEnv" .root }}
{{- end -}}

{{- /* Tells the controller and the data-plane Pods that workloads live in project namespaces. */ -}}
{{- define "aven-kubernetes-agent.projectNamespaceEnv" -}}
{{- if .Values.workloads.projectNamespaces.enabled }}
- name: AVEN_K8S_PROJECT_NAMESPACES
  value: "true"
- name: AVEN_K8S_NAMESPACE_PREFIX
  value: {{ .Values.workloads.projectNamespaces.prefix | quote }}
{{- end }}
{{- end -}}

{{- define "aven-kubernetes-agent.workloadRoleName" -}}
{{- printf "%s-workloads" (include "aven-kubernetes-agent.fullname" .) -}}
{{- end -}}

{{- /* The data-plane container's readiness: it serves only after it loaded its saved settings. */ -}}
{{- define "aven-kubernetes-agent.dataPlaneProbe" -}}
readinessProbe:
  httpGet:
    path: /ready
    port: status
  periodSeconds: 3
  failureThreshold: 2
{{- end -}}

{{- /* Pod-level settings shared by the data-plane workloads: security, scheduling and spreading replicas over nodes. */ -}}
{{- define "aven-kubernetes-agent.dataPlanePodSpec" -}}
serviceAccountName: {{ include "aven-kubernetes-agent.dataPlaneServiceAccountName" .root }}
automountServiceAccountToken: true
securityContext:
  {{- toYaml .root.Values.podSecurityContext | nindent 2 }}
{{- if .root.Values.dataPlane.topologySpread }}
topologySpreadConstraints:
  - maxSkew: 1
    topologyKey: kubernetes.io/hostname
    whenUnsatisfiable: ScheduleAnyway
    labelSelector:
      matchLabels:
        {{- include "aven-kubernetes-agent.dataPlaneSelector" . | nindent 8 }}
  - maxSkew: 1
    topologyKey: topology.kubernetes.io/zone
    whenUnsatisfiable: ScheduleAnyway
    labelSelector:
      matchLabels:
        {{- include "aven-kubernetes-agent.dataPlaneSelector" . | nindent 8 }}
{{- end }}
{{- with .root.Values.dataPlane.nodeSelector }}
nodeSelector:
  {{- toYaml . | nindent 2 }}
{{- end }}
{{- with .root.Values.dataPlane.affinity }}
affinity:
  {{- toYaml . | nindent 2 }}
{{- end }}
{{- with .root.Values.dataPlane.tolerations }}
tolerations:
  {{- toYaml . | nindent 2 }}
{{- end }}
{{- end -}}

{{- /* Keeps all but one replica of a data-plane role running through node drains. */ -}}
{{- define "aven-kubernetes-agent.dataPlanePDB" -}}
{{- if .root.Values.dataPlane.podDisruptionBudget }}
apiVersion: policy/v1
kind: PodDisruptionBudget
metadata:
  name: {{ include "aven-kubernetes-agent.dataPlaneName" . }}
  namespace: {{ .root.Release.Namespace }}
  labels:
    {{- include "aven-kubernetes-agent.labels" .root | nindent 4 }}
spec:
  maxUnavailable: 1
  selector:
    matchLabels:
      {{- include "aven-kubernetes-agent.dataPlaneSelector" . | nindent 6 }}
{{- end }}
{{- end -}}

{{- define "aven-kubernetes-agent.routesSecretName" -}}
{{- printf "%s-routes" (include "aven-kubernetes-agent.fullname" .) -}}
{{- end -}}

{{- define "aven-kubernetes-agent.meshSettingsName" -}}
{{- printf "%s-mesh-config" (include "aven-kubernetes-agent.fullname" .) -}}
{{- end -}}

{{- define "aven-kubernetes-agent.meshIdentityName" -}}
{{- printf "%s-mesh-id" (include "aven-kubernetes-agent.fullname" .) -}}
{{- end -}}

{{- define "aven-kubernetes-agent.wakeName" -}}
{{- printf "%s-wake" (include "aven-kubernetes-agent.fullname" .) -}}
{{- end -}}

{{- define "aven-kubernetes-agent.controllerServiceName" -}}
{{- printf "%s-controller" (include "aven-kubernetes-agent.fullname" .) -}}
{{- end -}}
