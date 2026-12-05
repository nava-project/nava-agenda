<script setup lang="ts">
// Formulario de los avisos de UN profesional (DEC-198, DEC-200): por dónde los recibe (correo, y
// WhatsApp cuando el despliegue lo ofrece), los tres avisos de evento (lo que hace el cliente),
// el resumen del día y el aviso previo. Se guarda con un botón y no al instante: el contacto se
// valida antes y guardar regenera los avisos previos de sus turnos. Sin el contacto del canal
// elegido no deja guardar con algún aviso activo, y lo dice en el campo.
import { computed, reactive, ref, watch } from 'vue'
import { BaseButton, BaseInput, BaseSelect, PhoneField } from '@/shared/ui'
import {
  DEFAULT_PHONE_COUNTRY,
  composePhone,
  nationalDigits,
  splitInternationalPhone,
} from '@/shared/model/phoneCountries'
import { saveProfessionalNotice } from '../api/professionalNoticeApi'
import {
  NOTICE_CHANNEL_OPTIONS,
  NOTICE_LEAD_OPTIONS,
  anyNoticeEnabled,
  channelUsesEmail,
  channelUsesWhatsApp,
  noticeEmailError,
  noticePhoneError,
  type NoticeChannel,
  type NoticeLeadMinutes,
  type ProfessionalNotice,
  type ProfessionalNoticeInput,
} from '../model/professionalNotice'
import OptionGroup from './OptionGroup.vue'
import SwitchField from './SwitchField.vue'

const props = defineProps<{
  notice: ProfessionalNotice
  /** `single`: la persona de este negocio (habla en segunda persona); `person`: uno entre varios. */
  who: 'single' | 'person'
  /** Correo que se ofrece mientras no haya uno guardado (el de contacto del negocio). */
  suggestedEmail?: string
  /** Teléfono que se ofrece al elegir WhatsApp mientras no haya uno guardado (el de contacto). */
  suggestedPhone?: string
  /** El despliegue puede avisar por WhatsApp (DEC-200); apagado, el formulario es solo de correo. */
  whatsappAvailable?: boolean
}>()
const emit = defineEmits<{ saved: [notice: ProfessionalNotice] }>()

function draftOf(notice: ProfessionalNotice): ProfessionalNoticeInput {
  return {
    noticeEmail: notice.noticeEmail ?? '',
    noticePhone: notice.noticePhone ?? '',
    channel: notice.channel ?? 'email',
    notifyNew: notice.notifyNew,
    notifyCancelled: notice.notifyCancelled,
    notifyRescheduled: notice.notifyRescheduled,
    digestEnabled: notice.digestEnabled,
    digestTime: notice.digestTime,
    leadEnabled: notice.leadEnabled,
    leadMinutes: notice.leadMinutes,
  }
}

// Sin correo guardado, el de contacto del negocio se ofrece ya escrito (editable): así «activar»
// los avisos es confirmar, no teclear. No se guarda hasta que la persona pulse «Guardar».
const draft = reactive<ProfessionalNoticeInput>(
  draftOf({
    ...props.notice,
    noticeEmail: props.notice.noticeEmail ?? props.suggestedEmail ?? null,
  }),
)

// El teléfono se escribe en dos casillas (país y número nacional), igual que en el resto de la
// app; `draft.noticePhone` sigue siendo el único valor: un E.164 completo, o '' sin teléfono.
const phoneCountryIso = ref(DEFAULT_PHONE_COUNTRY)
const phoneNational = ref('')

function composedPhone(): string {
  return phoneNational.value === '' ? '' : composePhone(phoneCountryIso.value, phoneNational.value)
}

function showPhone(value: string | null | undefined) {
  const parts = splitInternationalPhone(value ?? '')
  if (parts) {
    phoneCountryIso.value = parts.country
    phoneNational.value = parts.national
  } else {
    phoneNational.value = nationalDigits(value ?? '')
  }
}
showPhone(draft.noticePhone)

function onPhoneEdited() {
  draft.noticePhone = composedPhone()
}

function onPhoneCountry(iso: string) {
  phoneCountryIso.value = iso
  onPhoneEdited()
}

function onPhoneNational(value: string) {
  phoneNational.value = value
  onPhoneEdited()
}

// Al elegir WhatsApp sin teléfono, se ofrece el de contacto ya escrito (editable): activar es
// confirmar, no teclear. Solo al elegir: el formulario no nace «sin guardar».
function setChannel(channel: NoticeChannel) {
  draft.channel = channel
  if (channelUsesWhatsApp(channel) && !draft.noticePhone && props.suggestedPhone) {
    draft.noticePhone = props.suggestedPhone
    showPhone(props.suggestedPhone)
  }
}

const saving = ref(false)
const feedback = ref<'idle' | 'saved' | 'failed'>('idle')
const touchedEmail = ref(false)
const touchedPhone = ref(false)
const attemptedSave = ref(false)

watch(
  () => props.notice,
  (next) => {
    Object.assign(draft, draftOf(next))
    showPhone(draft.noticePhone)
  },
)

const saved = computed(() => draftOf(props.notice))
const dirty = computed(() => JSON.stringify({ ...draft }) !== JSON.stringify(saved.value))
// Sin WhatsApp disponible el canal efectivo es el correo, aunque haya otro guardado: es lo que se
// valida y lo que se envía.
const effective = computed<ProfessionalNoticeInput>(() =>
  props.whatsappAvailable ? { ...draft } : { ...draft, channel: 'email', noticePhone: '' },
)
const emailError = computed(() =>
  noticeEmailError(effective.value, props.who, props.notice.professionalName),
)
const phoneError = computed(() =>
  noticePhoneError(effective.value, props.who, props.notice.professionalName),
)
const showEmailError = computed(
  () => (touchedEmail.value || attemptedSave.value) && !!emailError.value,
)
const showPhoneError = computed(
  () => (touchedPhone.value || attemptedSave.value) && !!phoneError.value,
)
const showEmail = computed(() => channelUsesEmail(effective.value.channel))
const showWhatsApp = computed(() => channelUsesWhatsApp(effective.value.channel))
const viaEmailOnly = computed(() => effective.value.channel === 'email')
const nobodyHome = computed(() => !anyNoticeEnabled(draft))

const idPrefix = `notice-${props.notice.professionalId}`
const digestOptions = computed(() => {
  const options: { value: string; label: string }[] = []
  for (let minutes = 0; minutes < 24 * 60; minutes += 15) {
    const h = Math.floor(minutes / 60)
    const m = minutes % 60
    const hour12 = h % 12 === 0 ? 12 : h % 12
    options.push({
      value: `${String(h).padStart(2, '0')}:${String(m).padStart(2, '0')}`,
      label: `${hour12}:${String(m).padStart(2, '0')} ${h < 12 ? 'a. m.' : 'p. m.'}`,
    })
  }
  return options
})
const LEAD_OPTIONS = NOTICE_LEAD_OPTIONS.map((minutes) => ({
  value: String(minutes),
  label:
    minutes === 60
      ? '1 hora antes'
      : minutes === 120
        ? '2 horas antes'
        : `${minutes} minutos antes`,
}))
const leadValue = computed(() => String(draft.leadMinutes))

async function save() {
  attemptedSave.value = true
  if (emailError.value || phoneError.value || saving.value) return
  saving.value = true
  feedback.value = 'idle'
  const outcome = await saveProfessionalNotice(props.notice.professionalId, {
    ...effective.value,
    noticeEmail: (draft.noticeEmail ?? '').trim(),
    noticePhone: props.whatsappAvailable ? (draft.noticePhone ?? '').trim() : '',
  })
  saving.value = false
  if (outcome.kind === 'success') {
    feedback.value = 'saved'
    attemptedSave.value = false
    emit('saved', outcome.notice)
  } else {
    feedback.value = 'failed'
  }
}

function discard() {
  Object.assign(draft, draftOf(props.notice))
  showPhone(draft.noticePhone)
  feedback.value = 'idle'
  attemptedSave.value = false
}
</script>

<template>
  <form class="notice-form" novalidate :aria-busy="saving" @submit.prevent="save">
    <fieldset v-if="whatsappAvailable" class="notice-form__group">
      <legend class="notice-form__legend">Cómo recibe los avisos</legend>
      <OptionGroup
        :model-value="draft.channel"
        :options="NOTICE_CHANNEL_OPTIONS"
        label="Canal de los avisos"
        class="notice-form__channel"
        @update:model-value="setChannel"
      >
        <template #default="{ option, selected }">
          <span
            class="notice-form__lead-option"
            :class="{ 'notice-form__lead-option--selected': selected }"
          >
            {{ option.label }}
          </span>
        </template>
      </OptionGroup>
    </fieldset>

    <BaseInput
      v-if="showEmail"
      :id="`${idPrefix}-email`"
      :model-value="draft.noticeEmail ?? ''"
      type="email"
      autocomplete="email"
      label="Correo para los avisos"
      :hint="
        who === 'single'
          ? 'Aquí te llegan los avisos. Los clientes no lo ven.'
          : `Aquí le llegan los avisos a ${notice.professionalName}. Los clientes no lo ven.`
      "
      :error="showEmailError ? emailError : undefined"
      @update:model-value="draft.noticeEmail = String($event)"
      @blur="touchedEmail = true"
    />

    <div v-if="showWhatsApp" class="notice-form__phone">
      <PhoneField
        :country="phoneCountryIso"
        :national="phoneNational"
        :name="`${idPrefix}-phone`"
        label="WhatsApp para los avisos"
        tone="paper"
        :error="showPhoneError ? phoneError : undefined"
        @update:country="onPhoneCountry"
        @update:national="onPhoneNational"
        @blur="touchedPhone = true"
      />
      <p class="notice-form__note">
        {{
          who === 'single'
            ? 'Aquí te llegan los avisos por WhatsApp. Los clientes no lo ven.'
            : `Aquí le llegan los avisos por WhatsApp a ${notice.professionalName}. Los clientes no lo ven.`
        }}
      </p>
    </div>

    <fieldset class="notice-form__group">
      <legend class="notice-form__legend">Cuando un cliente…</legend>
      <SwitchField v-model="draft.notifyNew" label="Reserva un turno" />
      <SwitchField v-model="draft.notifyCancelled" label="Cancela su turno" />
      <SwitchField v-model="draft.notifyRescheduled" label="Cambia la hora de su turno" />
      <p class="notice-form__note">
        Los cambios que hace tu equipo desde el panel no generan aviso: ya sabes de ellos.
      </p>
    </fieldset>

    <fieldset class="notice-form__group">
      <legend class="notice-form__legend">Tu agenda</legend>
      <SwitchField
        v-model="draft.digestEnabled"
        label="Resumen del día"
        :hint="
          viaEmailOnly
            ? 'Un correo con los turnos confirmados de ese día. No se envía si no hay turnos.'
            : 'Un aviso con los turnos confirmados de ese día. No se envía si no hay turnos.'
        "
      />
      <div v-if="draft.digestEnabled" class="notice-form__nested">
        <BaseSelect
          :id="`${idPrefix}-digest-time`"
          :model-value="draft.digestTime"
          :options="digestOptions"
          label="Hora del resumen"
          @update:model-value="draft.digestTime = String($event)"
        />
      </div>
      <SwitchField
        v-model="draft.leadEnabled"
        label="Aviso antes de cada turno"
        :hint="
          viaEmailOnly
            ? 'Un correo corto poco antes de que empiece cada turno.'
            : 'Un aviso corto poco antes de que empiece cada turno.'
        "
      />
      <div v-if="draft.leadEnabled" class="notice-form__nested">
        <OptionGroup
          :model-value="leadValue"
          :options="LEAD_OPTIONS"
          label="Anticipación del aviso previo"
          class="notice-form__lead"
          @update:model-value="draft.leadMinutes = Number($event) as NoticeLeadMinutes"
        >
          <template #default="{ option, selected }">
            <span
              class="notice-form__lead-option"
              :class="{ 'notice-form__lead-option--selected': selected }"
            >
              {{ option.label }}
            </span>
          </template>
        </OptionGroup>
      </div>
    </fieldset>

    <p v-if="nobodyHome" class="notice-form__note">
      {{
        viaEmailOnly
          ? 'Con todo apagado no se envía ningún correo; el correo de arriba es opcional.'
          : 'Con todo apagado no se envía ningún aviso; el contacto de arriba es opcional.'
      }}
    </p>

    <div class="notice-form__actions">
      <BaseButton type="submit" :disabled="saving || (!dirty && feedback !== 'failed')">
        {{ saving ? 'Guardando…' : 'Guardar avisos' }}
      </BaseButton>
      <BaseButton v-if="dirty" type="button" variant="ghost" :disabled="saving" @click="discard">
        Descartar
      </BaseButton>
      <p class="notice-form__feedback" role="status" aria-live="polite">
        <template v-if="feedback === 'saved' && !dirty">Guardado.</template>
        <template v-else-if="feedback === 'failed'">
          No pudimos guardar los avisos. Revisa los datos e inténtalo de nuevo.
        </template>
      </p>
    </div>
  </form>
</template>

<style scoped>
.notice-form {
  display: flex;
  flex-direction: column;
  gap: 20px;
  min-width: 0;
}

.notice-form__group {
  display: flex;
  flex-direction: column;
  gap: 14px;
  min-width: 0;
  padding: 0;
  margin: 0;
  border: 0;
}

.notice-form__legend {
  padding: 0;
  margin-bottom: 4px;
  font-size: 12px;
  font-weight: 700;
  line-height: 16px;
  color: var(--color-brass-text);
  text-transform: uppercase;
  letter-spacing: 0.08em;
}

.notice-form__nested {
  padding-left: 14px;
  border-left: 2px solid color-mix(in srgb, var(--color-brass-body) 45%, transparent);
}

.notice-form__note {
  margin: 0;
  font-size: 13px;
  line-height: 18px;
  color: var(--color-text-secondary);
}

.notice-form__lead {
  --option-group-gap: 8px;

  /* Rejilla de 2 × 2: las cuatro opciones miden lo mismo y quedan parejas a cualquier ancho. */
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  max-width: 420px;
}

.notice-form__lead-option {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 100%;
  min-height: 44px;
  padding: 0 14px;
  box-sizing: border-box;
  font-size: var(--font-size-body-sm);
  color: var(--color-text-primary);
  background: var(--color-surface);
  border: var(--border-width-normal) solid var(--color-border-control);
  border-radius: var(--radius-md);
}

.option-group__option:hover .notice-form__lead-option {
  border-color: var(--option-hover-border);
}

.notice-form__lead-option--selected,
.option-group__option:hover .notice-form__lead-option--selected {
  background: var(--option-selected-bg);
  border-color: var(--option-selected-border);
  box-shadow: inset 0 0 0 1px var(--option-selected-border);
}

.notice-form__channel {
  --option-group-gap: 8px;

  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  max-width: 420px;
}

.notice-form__phone {
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.notice-form__actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 12px;
}

.notice-form__feedback {
  margin: 0;
  min-height: 20px;
  font-size: var(--font-size-body-sm);
  color: var(--color-text-secondary);
}
</style>
