<script setup lang="ts">
// Textos de los avisos al profesional (DEC-198): el negocio edita el asunto y el texto de cada
// aviso con marcadores como {cliente} u {hora}; el color, el logo y la estructura del correo no
// se editan, salen de la marca. Cada texto muestra cómo quedaría con datos de ejemplo, y se
// puede restaurar el de fábrica. Se guarda aviso por aviso.
import { ref } from 'vue'
import { BaseButton, BaseInput } from '@/shared/ui'
import { resetNoticeTemplate, saveNoticeTemplate } from '../api/professionalNoticeApi'
import {
  NOTICE_KIND_LABELS,
  previewNoticeText,
  type NoticeKind,
  type NoticeTemplate,
} from '../model/professionalNotice'

const props = defineProps<{ templates: NoticeTemplate[]; sampleName: string }>()

interface Row {
  template: NoticeTemplate
  subject: string
  body: string
  saving: boolean
  feedback: 'idle' | 'saved' | 'restored' | 'failed'
  open: boolean
}

const rows = ref<Row[]>(
  props.templates.map((template) => ({
    template,
    subject: template.subject,
    body: template.body,
    saving: false,
    feedback: 'idle',
    open: false,
  })),
)

function isDirty(row: Row): boolean {
  return row.subject !== row.template.subject || row.body !== row.template.body
}

function apply(row: Row, template: NoticeTemplate) {
  row.template = template
  row.subject = template.subject
  row.body = template.body
}

async function save(row: Row) {
  if (row.saving) return
  row.saving = true
  row.feedback = 'idle'
  const outcome = await saveNoticeTemplate(row.template.kind, row.subject, row.body)
  row.saving = false
  if (outcome.kind === 'success') {
    apply(row, outcome.template)
    row.feedback = 'saved'
  } else {
    row.feedback = 'failed'
  }
}

async function restore(row: Row) {
  if (row.saving) return
  row.saving = true
  row.feedback = 'idle'
  const outcome = await resetNoticeTemplate(row.template.kind)
  row.saving = false
  if (outcome.kind === 'success') {
    apply(row, outcome.template)
    row.feedback = 'restored'
  } else {
    row.feedback = 'failed'
  }
}

// Un marcador se escribe entre llaves; en la plantilla de Vue no caben dentro de una interpolación.
function braces(name: string): string {
  return '{' + name + '}'
}

function label(kind: NoticeKind) {
  return NOTICE_KIND_LABELS[kind]
}
</script>

<template>
  <ul class="templates">
    <li v-for="row in rows" :key="row.template.kind" class="templates__item">
      <button
        type="button"
        class="templates__toggle"
        :aria-expanded="row.open"
        :aria-controls="`template-${row.template.kind}`"
        @click="row.open = !row.open"
      >
        <span class="templates__copy">
          <span class="templates__title">{{ label(row.template.kind).title }}</span>
          <span class="templates__when">{{ label(row.template.kind).when }}</span>
        </span>
        <span v-if="row.template.custom" class="templates__badge">Texto propio</span>
        <span class="templates__chevron" aria-hidden="true">{{ row.open ? '−' : '+' }}</span>
      </button>

      <div v-if="row.open" :id="`template-${row.template.kind}`" class="templates__body">
        <BaseInput
          :id="`template-${row.template.kind}-subject`"
          v-model="row.subject"
          label="Asunto"
          :maxlength="150"
        />
        <div class="templates__field">
          <label :for="`template-${row.template.kind}-body`" class="templates__label">Texto</label>
          <textarea
            :id="`template-${row.template.kind}-body`"
            v-model="row.body"
            class="templates__textarea"
            rows="3"
            maxlength="1000"
          />
        </div>
        <p class="templates__placeholders">
          Puedes usar:
          <code v-for="name in row.template.placeholders" :key="name">{{ braces(name) }}</code>
        </p>

        <div class="templates__preview" aria-live="polite">
          <p class="templates__preview-label">Así se vería, con datos de ejemplo</p>
          <p class="templates__preview-subject">{{ previewNoticeText(row.subject, sampleName) }}</p>
          <p class="templates__preview-text">{{ previewNoticeText(row.body, sampleName) }}</p>
        </div>

        <div class="templates__actions">
          <BaseButton type="button" :disabled="row.saving || !isDirty(row)" @click="save(row)">
            {{ row.saving ? 'Guardando…' : 'Guardar texto' }}
          </BaseButton>
          <BaseButton
            v-if="row.template.custom"
            type="button"
            variant="ghost"
            :disabled="row.saving"
            @click="restore(row)"
          >
            Restaurar el original
          </BaseButton>
          <p class="templates__feedback" role="status" aria-live="polite">
            <template v-if="row.feedback === 'saved'">Guardado.</template>
            <template v-else-if="row.feedback === 'restored'">Texto original restaurado.</template>
            <template v-else-if="row.feedback === 'failed'">
              No pudimos guardar el texto. Revisa que los marcadores sean de la lista.
            </template>
          </p>
        </div>
      </div>
    </li>
  </ul>
</template>

<style scoped>
.templates {
  display: flex;
  flex-direction: column;
  gap: 8px;
  padding: 0;
  margin: 0;
  list-style: none;
}

.templates__item {
  background: var(--color-surface);
  border: var(--border-width-normal) solid var(--color-border-control);
  border-radius: var(--radius-md);
}

.templates__toggle {
  display: flex;
  align-items: center;
  gap: 12px;
  width: 100%;
  min-height: 56px;
  padding: 10px 14px;
  box-sizing: border-box;
  font: inherit;
  color: var(--color-text-primary);
  text-align: left;
  cursor: pointer;
  background: none;
  border: 0;
}

.templates__copy {
  display: flex;
  flex: 1 1 auto;
  flex-direction: column;
  min-width: 0;
}

.templates__title {
  font-size: var(--font-size-body-sm);
  font-weight: 600;
}

.templates__when {
  font-size: 13px;
  color: var(--color-text-secondary);
}

.templates__badge {
  flex: 0 0 auto;
  padding: 2px 8px;
  font-size: 12px;
  font-weight: 600;
  color: var(--color-brass-text);
  background: color-mix(in srgb, var(--color-brass-body) 13%, var(--color-surface));
  border-radius: var(--radius-sm);
}

.templates__chevron {
  flex: 0 0 auto;
  width: 20px;
  font-size: 20px;
  color: var(--color-brass-text);
  text-align: center;
}

.templates__body {
  display: flex;
  flex-direction: column;
  gap: 14px;
  padding: 4px 14px 16px;
}

.templates__field {
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.templates__label {
  font-family: var(--font-sans);
  font-size: 13px;
  font-weight: 500;
  line-height: 18px;
  color: var(--color-text-secondary);
}

.templates__textarea {
  width: 100%;
  min-height: 88px;
  padding: 10px 12px;
  box-sizing: border-box;
  font: inherit;
  line-height: 22px;
  color: var(--color-text-primary);
  resize: vertical;
  background: var(--color-surface);
  border: var(--border-width-normal) solid var(--color-border-control);
  border-radius: var(--radius-md);
}

.templates__placeholders {
  margin: 0;
  font-size: 13px;
  line-height: 24px;
  color: var(--color-text-secondary);
}

.templates__placeholders code {
  display: inline-block;
  padding: 0 6px;
  margin: 0 4px 0 0;
  font-size: 12px;
  color: var(--color-brass-text);
  background: color-mix(in srgb, var(--color-brass-body) 11%, var(--color-surface));
  border-radius: 4px;
}

.templates__preview {
  padding: 12px 14px;
  background: color-mix(in srgb, var(--color-brass-body) 7%, var(--color-surface));
  border-left: 3px solid var(--color-brass-body);
  border-radius: 0 var(--radius-md) var(--radius-md) 0;
}

.templates__preview-label {
  margin: 0 0 6px;
  font-size: 12px;
  font-weight: 700;
  color: var(--color-brass-text);
  text-transform: uppercase;
  letter-spacing: 0.08em;
}

.templates__preview-subject {
  margin: 0 0 4px;
  font-size: var(--font-size-body-sm);
  font-weight: 600;
  overflow-wrap: anywhere;
}

.templates__preview-text {
  margin: 0;
  font-size: var(--font-size-body-sm);
  line-height: 20px;
  overflow-wrap: anywhere;
}

.templates__actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 12px;
}

.templates__feedback {
  min-height: 20px;
  margin: 0;
  font-size: var(--font-size-body-sm);
  color: var(--color-text-secondary);
}
</style>
