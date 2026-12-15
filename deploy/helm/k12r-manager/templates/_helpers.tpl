{{/* Release-scoped name: the release name when it contains "k12r", else <release>-k12r. */}}
{{- define "k12r-manager.fullname" -}}
{{- if contains "k12r" .Release.Name -}}
{{- .Release.Name | trunc 63 | trimSuffix "-" -}}
{{- else -}}
{{- printf "%s-k12r" .Release.Name | trunc 63 | trimSuffix "-" -}}
{{- end -}}
{{- end -}}

{{- define "k12r-manager.selectorLabels" -}}
app.kubernetes.io/name: k12r-manager
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end -}}

{{- define "k12r-manager.labels" -}}
helm.sh/chart: {{ printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" | trunc 63 | trimSuffix "-" }}
{{ include "k12r-manager.selectorLabels" . }}
app.kubernetes.io/version: {{ .Chart.AppVersion | quote }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
{{- end -}}

{{- define "k12r-manager.image" -}}
{{- printf "%s:%s" .Values.image.repository (default .Chart.AppVersion .Values.image.tag) -}}
{{- end -}}

{{- define "k12r-manager.databaseSecretName" -}}
{{- default (printf "%s-database" (include "k12r-manager.fullname" .)) .Values.database.existingSecret -}}
{{- end -}}

{{/*
The bundled PostgreSQL password: the value, else the one already stored in the
Secret (kept across upgrades), else a random one. The result is written back to
.Values so every template in this render sees the same password.
*/}}
{{- define "k12r-manager.postgresqlPassword" -}}
{{- if not .Values.postgresql.auth.password -}}
{{- $existing := lookup "v1" "Secret" .Release.Namespace (printf "%s-postgresql" (include "k12r-manager.fullname" .)) -}}
{{- if and $existing $existing.data (index $existing.data "password") -}}
{{- $_ := set .Values.postgresql.auth "password" (index $existing.data "password" | b64dec) -}}
{{- else -}}
{{- $_ := set .Values.postgresql.auth "password" (randAlphaNum 24) -}}
{{- end -}}
{{- end -}}
{{- .Values.postgresql.auth.password -}}
{{- end -}}

{{/* Validates tcpPassthrough: a known provider and at least one host. */}}
{{- define "k12r-manager.passthroughCheck" -}}
{{- if not (has .Values.tcpPassthrough.provider (list "traefik" "gatewayApi")) }}
{{- fail (printf "tcpPassthrough.provider must be traefik or gatewayApi, got %q" .Values.tcpPassthrough.provider) }}
{{- end }}
{{- if not (or .Values.tcpPassthrough.apiHost .Values.tcpPassthrough.tunnelHost) }}
{{- fail "tcpPassthrough.enabled needs tcpPassthrough.apiHost and/or tcpPassthrough.tunnelHost" }}
{{- end }}
{{- end }}

{{/* The Secret with the HTTPS certificate: tls.existingSecret, else the one cert-manager fills, else empty. */}}
{{- define "k12r-manager.tlsSecretName" -}}
{{- if .Values.tls.existingSecret -}}
{{- .Values.tls.existingSecret -}}
{{- else if .Values.tls.certManager.enabled -}}
{{- default (printf "%s-api-tls" (include "k12r-manager.fullname" .)) .Values.tls.certManager.secretName -}}
{{- end -}}
{{- end -}}

{{- define "k12r-manager.certManagerDNSNames" -}}
{{- $names := .Values.tls.certManager.dnsNames -}}
{{- if not $names -}}
{{- if .Values.tcpPassthrough.apiHost -}}
{{- $names = list .Values.tcpPassthrough.apiHost -}}
{{- end -}}
{{- end -}}
{{- toJson $names -}}
{{- end -}}
