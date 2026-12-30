{{- define "archivist.name" -}}
{{- default .Chart.Name .Values.nameOverride | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{- define "archivist.fullname" -}}
{{- if .Values.fullnameOverride -}}
{{- .Values.fullnameOverride | trunc 63 | trimSuffix "-" -}}
{{- else if contains (include "archivist.name" .) .Release.Name -}}
{{- .Release.Name | trunc 63 | trimSuffix "-" -}}
{{- else -}}
{{- printf "%s-%s" .Release.Name (include "archivist.name" .) | trunc 63 | trimSuffix "-" -}}
{{- end -}}
{{- end -}}

{{- define "archivist.selectorLabels" -}}
app.kubernetes.io/name: {{ include "archivist.name" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end -}}

{{- define "archivist.labels" -}}
helm.sh/chart: {{ printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" | trunc 63 | trimSuffix "-" }}
{{ include "archivist.selectorLabels" . }}
app.kubernetes.io/version: {{ .Chart.AppVersion | quote }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
{{- end -}}

{{- define "archivist.image" -}}
{{- if .Values.image.digest -}}
{{- printf "%s@%s" .Values.image.repository .Values.image.digest -}}
{{- else -}}
{{- printf "%s:%s" .Values.image.repository (default .Chart.AppVersion .Values.image.tag) -}}
{{- end -}}
{{- end -}}

{{- define "archivist.claim" -}}
{{- default (include "archivist.fullname" .) .Values.persistence.existingClaim -}}
{{- end -}}

{{/*
The plain settings: what the chart sets, then .Values.env over it. The
address and the data directory are the chart's own (the probes, the Service
and the volume rely on them), and so is DATABASE_URL, which comes from the
Secret only.
*/}}
{{- define "archivist.env" -}}
{{- range $fixed := list "ADDR" "DATA_DIR" "DATABASE_URL" -}}
{{- if hasKey $.Values.env $fixed -}}
{{- fail (printf "env.%s: the chart sets this itself (DATABASE_URL comes from database.existingSecret)" $fixed) -}}
{{- end -}}
{{- end -}}
{{- $env := dict "MIGRATE" (ternary "1" "0" .Values.database.migrate) "COOKIE_SECURE" (ternary "1" "0" .Values.cookieSecure) "TRUSTED_PROXIES" (toString .Values.trustedProxies) "GOMEMLIMIT" .Values.goMemLimit -}}
{{- if .Values.publicURL -}}
{{- $_ := set $env "PUBLIC_URL" .Values.publicURL -}}
{{- end -}}
{{- $env = merge (deepCopy .Values.env) $env -}}
{{- range $name := keys $env | sortAlpha }}
- name: {{ $name }}
  value: {{ get $env $name | quote }}
{{- end }}
{{- end -}}
