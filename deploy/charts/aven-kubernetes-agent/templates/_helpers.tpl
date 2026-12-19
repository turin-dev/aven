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
