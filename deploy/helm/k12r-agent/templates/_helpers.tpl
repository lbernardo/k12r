{{/* Release-scoped name: the release name when it contains "k12r-agent", else <release>-k12r-agent. */}}
{{- define "k12r-agent.fullname" -}}
{{- if contains "k12r-agent" .Release.Name -}}
{{- .Release.Name | trunc 63 | trimSuffix "-" -}}
{{- else -}}
{{- printf "%s-k12r-agent" .Release.Name | trunc 63 | trimSuffix "-" -}}
{{- end -}}
{{- end -}}

{{- define "k12r-agent.selectorLabels" -}}
app.kubernetes.io/name: k12r-agent
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end -}}

{{- define "k12r-agent.labels" -}}
helm.sh/chart: {{ printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" | trunc 63 | trimSuffix "-" }}
{{ include "k12r-agent.selectorLabels" . }}
app.kubernetes.io/version: {{ .Chart.AppVersion | quote }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
{{- end -}}

{{- define "k12r-agent.image" -}}
{{- printf "%s:%s" .Values.image.repository (default .Chart.AppVersion .Values.image.tag) -}}
{{- end -}}

{{- define "k12r-agent.secretName" -}}
{{- default (include "k12r-agent.fullname" .) .Values.existingSecret -}}
{{- end -}}
