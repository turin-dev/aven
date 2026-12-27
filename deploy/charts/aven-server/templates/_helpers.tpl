{{- define "aven-server.fullname" -}}
{{- if .Values.fullnameOverride -}}
{{- .Values.fullnameOverride | trunc 55 | trimSuffix "-" -}}
{{- else -}}
{{- printf "%s-%s" .Release.Name .Chart.Name | trunc 55 | trimSuffix "-" -}}
{{- end -}}
{{- end -}}

{{- define "aven-server.selector" -}}
app.kubernetes.io/name: {{ .Chart.Name }}
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end -}}

{{- define "aven-server.labels" -}}
{{ include "aven-server.selector" . }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
helm.sh/chart: {{ .Chart.Name }}-{{ .Chart.Version | replace "+" "_" }}
{{- end -}}

{{- define "aven-server.host" -}}
{{- $url := urlParse (required "publicURL is required" .Values.publicURL) -}}
{{- if ne $url.scheme "https" -}}
{{- fail "publicURL must be an https:// URL; remote agents connect over TLS only" -}}
{{- end -}}
{{- $url.host -}}
{{- end -}}
