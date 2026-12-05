<script setup lang="ts">
// Contenido de la sección «Avisos» de Configuración (DEC-198, DEC-200): qué avisos recibe quien
// atiende, por correo y, si el despliegue lo ofrece, por WhatsApp, y el texto de cada uno. Con UNA sola persona en el negocio, el formulario va directo (su correo
// sale del contacto del negocio, editable); con varias, cada profesional tiene el suyo, con su
// propio correo, en una lista que se despliega. El texto de los avisos es del negocio.
import { computed, onMounted, ref } from 'vue'
import { BaseAlert, BaseButton, DiamondLoader } from '@/shared/ui'
import { fetchNoticeTemplates, fetchProfessionalNotices } from '../api/professionalNoticeApi'
import type { NoticeTemplate, ProfessionalNotice } from '../model/professionalNotice'
import NoticeSettingsForm from './NoticeSettingsForm.vue'
import NoticeTemplatesEditor from './NoticeTemplatesEditor.vue'

defineProps<{ contactEmail?: string; contactPhone?: string }>()

type Status = 'loading' | 'ready' | 'network-error' | 'unexpected-error'

const status = ref<Status>('loading')
const notices = ref<ProfessionalNotice[]>([])
const templates = ref<NoticeTemplate[] | null>(null)
const whatsappAvailable = ref(false)
const openId = ref<string | null>(null)

const single = computed(() => notices.value.length === 1)
// Los textos del negocio solo viajan por correo: por WhatsApp sale el texto aprobado por Meta.
const anyWhatsApp = computed(
  () => whatsappAvailable.value && notices.value.some((n) => n.channel !== 'email'),
)

async function load() {
  status.value = 'loading'
  const [list, tpl] = await Promise.all([fetchProfessionalNotices(), fetchNoticeTemplates()])
  if (list.kind !== 'success') {
    status.value = list.kind
    return
  }
  notices.value = list.items
  whatsappAvailable.value = list.whatsappAvailable
  templates.value = tpl.kind === 'success' ? tpl.items : null
  status.value = 'ready'
}

function onSaved(updated: ProfessionalNotice) {
  notices.value = notices.value.map((n) =>
    n.professionalId === updated.professionalId ? updated : n,
  )
}

function summary(n: ProfessionalNotice): string {
  const channel = whatsappAvailable.value ? n.channel : 'email'
  const hasContact =
    (channel !== 'whatsapp' && !!n.noticeEmail) || (channel !== 'email' && !!n.noticePhone)
  if (!hasContact) {
    return channel === 'email' ? 'Sin correo: no recibe avisos' : 'Sin contacto: no recibe avisos'
  }
  const parts: string[] = []
  if (n.notifyNew || n.notifyCancelled || n.notifyRescheduled) parts.push('avisos de clientes')
  if (n.digestEnabled) parts.push('resumen del día')
  if (n.leadEnabled) parts.push('aviso previo')
  if (!parts.length) return 'Todo apagado'
  if (channel === 'whatsapp') parts.push('por WhatsApp')
  else if (channel === 'both') parts.push('por correo y WhatsApp')
  return parts.join(' · ')
}

onMounted(load)
</script>

<template>
  <div class="notices" :aria-busy="status === 'loading'">
    <div v-if="status === 'loading'" role="status">
      <DiamondLoader label="Cargando tus avisos" layout="inline" />
    </div>

    <BaseAlert
      v-else-if="status !== 'ready'"
      :variant="status === 'network-error' ? 'warning' : 'danger'"
      :title="status === 'network-error' ? 'No pudimos conectar' : 'No pudimos cargar los avisos'"
      role="alert"
    >
      {{
        status === 'network-error'
          ? 'Revisa tu conexión e inténtalo de nuevo.'
          : 'Inténtalo de nuevo en unos segundos.'
      }}
      <template #action>
        <BaseButton type="button" @click="load">Reintentar</BaseButton>
      </template>
    </BaseAlert>

    <template v-else>
      <p v-if="!notices.length" class="notices__empty">
        Cuando agregues a quien atiende, aquí elegirás qué avisos recibe por correo.
      </p>

      <NoticeSettingsForm
        v-else-if="single"
        :notice="notices[0]!"
        who="single"
        :suggested-email="contactEmail"
        :suggested-phone="contactPhone"
        :whatsapp-available="whatsappAvailable"
        @saved="onSaved"
      />

      <ul v-else class="notices__list">
        <li v-for="notice in notices" :key="notice.professionalId" class="notices__person">
          <button
            type="button"
            class="notices__toggle"
            :aria-expanded="openId === notice.professionalId"
            :aria-controls="`notices-${notice.professionalId}`"
            @click="openId = openId === notice.professionalId ? null : notice.professionalId"
          >
            <span class="notices__copy">
              <span class="notices__name">{{ notice.professionalName }}</span>
              <span class="notices__summary">{{ summary(notice) }}</span>
            </span>
            <span class="notices__chevron" aria-hidden="true">
              {{ openId === notice.professionalId ? '−' : '+' }}
            </span>
          </button>
          <div
            v-if="openId === notice.professionalId"
            :id="`notices-${notice.professionalId}`"
            class="notices__form"
          >
            <NoticeSettingsForm
              :notice="notice"
              who="person"
              :whatsapp-available="whatsappAvailable"
              @saved="onSaved"
            />
          </div>
        </li>
      </ul>

      <section
        v-if="templates && notices.length"
        class="notices__texts"
        aria-labelledby="notices-texts-title"
      >
        <h3 id="notices-texts-title" class="notices__texts-title">Textos de los avisos</h3>
        <p class="notices__texts-note">
          Cambia lo que dicen. El color, el logo y la forma del correo salen de la marca de tu
          negocio.
        </p>
        <p v-if="anyWhatsApp" class="notices__texts-meta">
          Por WhatsApp se envía el texto aprobado por Meta; estos textos se usan en el correo.
        </p>
        <NoticeTemplatesEditor
          :templates="templates"
          :sample-name="notices[0]?.professionalName ?? ''"
        />
      </section>
    </template>
  </div>
</template>

<style scoped>
.notices {
  display: flex;
  flex-direction: column;
  gap: 24px;
  min-width: 0;
}

.notices__empty {
  margin: 0;
  font-size: var(--font-size-body-sm);
  color: var(--color-text-secondary);
}

.notices__list {
  display: flex;
  flex-direction: column;
  gap: 8px;
  padding: 0;
  margin: 0;
  list-style: none;
}

.notices__person {
  background: var(--color-surface);
  border: var(--border-width-normal) solid var(--color-border-control);
  border-radius: var(--radius-md);
}

.notices__toggle {
  display: flex;
  align-items: center;
  gap: 12px;
  width: 100%;
  min-height: 60px;
  padding: 10px 14px;
  box-sizing: border-box;
  font: inherit;
  color: var(--color-text-primary);
  text-align: left;
  cursor: pointer;
  background: none;
  border: 0;
}

.notices__copy {
  display: flex;
  flex: 1 1 auto;
  flex-direction: column;
  min-width: 0;
}

.notices__name {
  font-size: var(--font-size-body-sm);
  font-weight: 600;
}

.notices__summary {
  font-size: 13px;
  color: var(--color-text-secondary);
}

.notices__chevron {
  flex: 0 0 auto;
  width: 20px;
  font-size: 20px;
  color: var(--color-brass-text);
  text-align: center;
}

.notices__form {
  padding: 4px 14px 18px;
}

.notices__texts {
  display: flex;
  flex-direction: column;
  gap: 10px;
  padding-top: 20px;
  border-top: 1px dashed var(--color-border-control);
}

.notices__texts-title {
  margin: 0;
  font-family: var(--font-display);
  font-size: 22px;
  font-weight: 400;
  color: var(--color-text-primary);
}

.notices__texts-meta {
  padding: 10px 14px;
  margin: 0 0 4px;
  font-size: var(--font-size-body-sm);
  color: var(--color-text-primary);
  background: color-mix(in srgb, var(--color-brass-body) 13%, var(--color-surface));
  border-left: 3px solid var(--color-brass-body);
  border-radius: var(--radius-md);
}

.notices__texts-note {
  margin: 0 0 4px;
  font-size: var(--font-size-body-sm);
  color: var(--color-text-secondary);
}
</style>
