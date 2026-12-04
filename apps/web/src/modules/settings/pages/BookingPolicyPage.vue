<script setup lang="ts">
// Pantalla "Reserva pública" (HU-093): consultar y actualizar anticipación,
// ventana, rejilla y política de cancelación tardía del negocio activo, y
// la ventana propia de cada profesional (DEC-169, ProfessionalWindowPanel).
// Estados discriminados: carga inicial, listo, guardando, error de campo,
// conflicto de versión, error recuperable y éxito (mismo criterio que
// SettingsPage.vue/HU-020). Un error recuperable NUNCA borra lo que el
// profesional ya escribió; solo un guardado exitoso confirmado por el servidor
// reemplaza los valores del formulario. `versionToken` viaja aparte del
// formulario (precondición `If-Match` de la siguiente escritura, CA-093-02),
// nunca como un campo editable.
import { computed, onMounted, reactive, ref, watch } from 'vue'
import { useToast, useVocabulary } from '@/shared/composables'
import { isEmployeeProfile } from '@/shared/model'
import { BaseAlert, BaseButton, BaseInput, ContentReveal, DiamondLoader } from '@/shared/ui'
import { fetchBookingPolicy, saveBookingPolicy } from '../api/bookingPolicyApi'
import ProfessionalWindowPanel from '../components/ProfessionalWindowPanel.vue'
import BookingPolicyPreview from '../components/BookingPolicyPreview.vue'
import SaveBar from '../components/SaveBar.vue'
import SettingsPanel from '../components/SettingsPanel.vue'
import SwitchField from '../components/SwitchField.vue'
import { toFormValues, type BookingPolicyFormValues } from '../model/bookingPolicy'
import {
  validateAdvanceWithinWindow,
  validateCancellationDeadlineMinutes,
  validateClientCancellationLimit,
  validateClientRescheduleLimit,
  validateLateCancellationCoherence,
  validateMaxAdvanceDays,
  validateMinAdvanceMinutes,
  SLOT_GRID_MINUTES_CEIL,
  validateSlotGridMinutes,
} from '../validation/bookingPolicyValidation'

type LoadStatus = 'loading' | 'ready' | 'load-error'
type SaveStatus =
  | 'idle'
  | 'saving'
  | 'saved'
  | 'validation-error'
  | 'version-conflict'
  | 'network-error'
  | 'unexpected-error'

const loadStatus = ref<LoadStatus>('loading')
const saveStatus = ref<SaveStatus>('idle')

const form = reactive<BookingPolicyFormValues>({
  minAdvanceMinutes: 60,
  maxAdvanceDays: 3,
  slotGridMinutes: 15,
  cancellationDeadlineMinutes: 20,
  lateCancellationClientAllowed: true,
  lateCancellationReasonRequired: true,
  clientRescheduleLimit: 2,
  clientCancellationAllowed: true,
  clientCancellationLimit: null,
})
// Último valor confirmado por el servidor: contra él se mide qué cambió y a él
// vuelve «Descartar».
const savedForm = ref<BookingPolicyFormValues>({ ...form })
// El token de la última lectura confirmada: precondición de la siguiente
// escritura (CA-093-02), nunca expuesto como campo del formulario.
let currentVersionToken = ''

type FieldErrors = Partial<
  Record<
    | 'minAdvanceMinutes'
    | 'maxAdvanceDays'
    | 'slotGridMinutes'
    | 'cancellationDeadlineMinutes'
    | 'lateCancellation'
    | 'clientRescheduleLimit'
    | 'clientCancellationLimit',
    string
  >
>
const fieldErrors = ref<FieldErrors>({})
const attemptedSubmit = ref(false)
// La confirmación persistente sigue en la pantalla; el aviso emergente la
// acompaña (DEC-095).
const toast = useToast()
const v = useVocabulary()

// requestToken evita que una carga inicial obsoleta sobrescriba el
// formulario con datos viejos (mismo criterio que SettingsPage.vue).
let requestToken = 0

async function load() {
  const token = ++requestToken
  loadStatus.value = 'loading'
  const outcome = await fetchBookingPolicy()
  if (token !== requestToken) return

  if (outcome.kind === 'success') {
    Object.assign(form, toFormValues(outcome.policy))
    savedForm.value = { ...form }
    currentVersionToken = outcome.policy.versionToken
    loadStatus.value = 'ready'
    return
  }
  loadStatus.value = 'load-error'
}

onMounted(load)

function runValidation(): FieldErrors {
  const errors: FieldErrors = {}
  const minAdvanceError = validateMinAdvanceMinutes(form.minAdvanceMinutes)
  if (minAdvanceError) errors.minAdvanceMinutes = minAdvanceError
  const maxAdvanceError = validateMaxAdvanceDays(form.maxAdvanceDays)
  if (maxAdvanceError) errors.maxAdvanceDays = maxAdvanceError
  const gridError = validateSlotGridMinutes(form.slotGridMinutes)
  if (gridError) errors.slotGridMinutes = gridError
  const deadlineError = validateCancellationDeadlineMinutes(form.cancellationDeadlineMinutes)
  if (deadlineError) errors.cancellationDeadlineMinutes = deadlineError
  if (!errors.minAdvanceMinutes && !errors.maxAdvanceDays) {
    const windowError = validateAdvanceWithinWindow(form.minAdvanceMinutes, form.maxAdvanceDays)
    if (windowError) errors.minAdvanceMinutes = windowError
  }
  const coherenceError = validateLateCancellationCoherence(
    form.lateCancellationClientAllowed,
    form.lateCancellationReasonRequired,
  )
  if (coherenceError) errors.lateCancellation = coherenceError
  const rescheduleLimitError = validateClientRescheduleLimit(form.clientRescheduleLimit)
  if (rescheduleLimitError) errors.clientRescheduleLimit = rescheduleLimitError
  // Con el interruptor apagado el tope no se usa: no se valida lo que no se ve.
  const cancellationLimitError = form.clientCancellationAllowed
    ? validateClientCancellationLimit(form.clientCancellationLimit)
    : undefined
  if (cancellationLimitError) errors.clientCancellationLimit = cancellationLimitError
  return errors
}

function onNumberFieldInput(
  field: 'minAdvanceMinutes' | 'maxAdvanceDays' | 'cancellationDeadlineMinutes',
  value: string | number,
) {
  form[field] = Number(value)
  if (attemptedSubmit.value) fieldErrors.value = runValidation()
}

// La rejilla nunca supera una hora (DEC-133): el tope se aplica al teclear,
// no solo al guardar. Si el valor ya estaba en el tope, Vue no vuelve a
// pintar el campo, así que se reescribe el DOM para que no quede el exceso.
function onSlotGridInput(value: string | number) {
  form.slotGridMinutes = Math.min(Number(value), SLOT_GRID_MINUTES_CEIL)
  if (attemptedSubmit.value) fieldErrors.value = runValidation()
}

function capSlotGridField(event: Event) {
  const input = event.target
  if (input instanceof HTMLInputElement && Number(input.value) > SLOT_GRID_MINUTES_CEIL) {
    input.value = String(SLOT_GRID_MINUTES_CEIL)
  }
}

// Un límite vacío es «sin límite» (null), no 0: el cero significa «no se permite» (DEC-197).
function onLimitFieldInput(
  field: 'clientRescheduleLimit' | 'clientCancellationLimit',
  value: string | number,
) {
  form[field] = value === '' || value === null ? null : Number(value)
  if (attemptedSubmit.value) fieldErrors.value = runValidation()
}

function onClientCancellationAllowedInput(value: boolean) {
  form.clientCancellationAllowed = value
  if (attemptedSubmit.value) fieldErrors.value = runValidation()
}

function onLateCancellationClientAllowedInput(value: boolean) {
  form.lateCancellationClientAllowed = value
  if (attemptedSubmit.value) fieldErrors.value = runValidation()
}

function onLateCancellationReasonRequiredInput(value: boolean) {
  form.lateCancellationReasonRequired = value
  if (attemptedSubmit.value) fieldErrors.value = runValidation()
}

const windowDirty = computed(
  () =>
    form.minAdvanceMinutes !== savedForm.value.minAdvanceMinutes ||
    form.maxAdvanceDays !== savedForm.value.maxAdvanceDays ||
    form.slotGridMinutes !== savedForm.value.slotGridMinutes,
)
const cancellationDirty = computed(
  () =>
    form.cancellationDeadlineMinutes !== savedForm.value.cancellationDeadlineMinutes ||
    form.lateCancellationClientAllowed !== savedForm.value.lateCancellationClientAllowed ||
    form.lateCancellationReasonRequired !== savedForm.value.lateCancellationReasonRequired,
)
const selfServiceDirty = computed(
  () =>
    form.clientRescheduleLimit !== savedForm.value.clientRescheduleLimit ||
    form.clientCancellationAllowed !== savedForm.value.clientCancellationAllowed ||
    form.clientCancellationLimit !== savedForm.value.clientCancellationLimit,
)
const dirty = computed(() => windowDirty.value || cancellationDirty.value || selfServiceDirty.value)
const dirtySummary = computed(() =>
  [
    windowDirty.value && 'Ventana de reserva',
    cancellationDirty.value && 'Cancelación',
    selfServiceDirty.value && 'Autogestión del cliente',
  ]
    .filter(Boolean)
    .join(' · '),
)

// Una confirmación de «Guardado» deja de ser cierta en cuanto vuelve a haber
// cambios sin guardar.
watch(dirty, (isDirty) => {
  if (isDirty && saveStatus.value === 'saved') saveStatus.value = 'idle'
})

function onDiscard() {
  Object.assign(form, savedForm.value)
  fieldErrors.value = {}
  attemptedSubmit.value = false
  if (saveStatus.value === 'validation-error') saveStatus.value = 'idle'
}

async function onSubmit() {
  // Guardia de doble envío (mismo patrón que SettingsPage.vue).
  if (saveStatus.value === 'saving') return

  attemptedSubmit.value = true
  const errors = runValidation()
  fieldErrors.value = errors
  if (Object.keys(errors).length > 0) return

  saveStatus.value = 'saving'
  const outcome = await saveBookingPolicy(form, currentVersionToken)

  switch (outcome.kind) {
    case 'success':
      Object.assign(form, toFormValues(outcome.policy))
      savedForm.value = { ...form }
      currentVersionToken = outcome.policy.versionToken
      saveStatus.value = 'saved'
      toast.success('Política de reservas guardada', {
        detail: 'Las nuevas reglas se aplican a las próximas reservas.',
      })
      return
    case 'validation-error':
      saveStatus.value = 'validation-error'
      return
    case 'version-conflict':
      saveStatus.value = 'version-conflict'
      return
    case 'network-error':
      saveStatus.value = 'network-error'
      return
    case 'unexpected-error':
      saveStatus.value = 'unexpected-error'
  }
}

function onRetryLoad() {
  void load()
}

// CA-093-02: la única recuperación correcta de un conflicto de versión es
// recargar la representación vigente, nunca reintentar con el mismo token.
function onReloadAfterConflict() {
  void load()
}
</script>

<template>
  <section class="booking-policy-page" aria-labelledby="booking-policy-page-title">
    <header class="booking-policy-page__header">
      <h1
        v-if="isEmployeeProfile"
        id="booking-policy-page-title"
        class="booking-policy-page__title"
      >
        Mi reserva
      </h1>
      <h1
        v-else
        id="booking-policy-page-title"
        class="booking-policy-page__title"
        aria-label="Configuración de reserva pública"
      >
        <span class="booking-policy-page__title--desktop">Configuración de reserva pública</span>
        <span class="booking-policy-page__title--mobile">Reserva pública</span>
      </h1>
      <p class="booking-policy-page__subtitle">
        {{
          isEmployeeProfile
            ? `Usa tu propia ventana de reserva o la ${v.ofTheBusiness}.`
            : 'Define cuándo pueden reservar tus clientes y hasta cuándo pueden cancelar.'
        }}
      </p>
    </header>

    <!-- Carga → formulario sin parpadeo (#817): el esqueleto se desvanece por
         encima del contenido ya montado, en lugar de un mode="out-in". -->
    <ContentReveal class="booking-policy-page__stage" :loading="loadStatus === 'loading'">
      <template #loading>
        <div class="booking-policy-page__state" role="status" aria-live="polite">
          <DiamondLoader label="Cargando la configuración…" layout="overlay" />
          <div class="booking-policy-page__skeletons" aria-hidden="true">
            <span v-for="n in 2" :key="n" class="booking-policy-page__skeleton" />
          </div>
        </div>
      </template>

      <BaseAlert
        v-if="loadStatus === 'load-error'"
        key="error"
        variant="warning"
        title="No pudimos cargar la configuración"
        role="alert"
      >
        Revisa tu conexión e inténtalo de nuevo.
        <template #action>
          <BaseButton variant="secondary" type="button" @click="onRetryLoad">Reintentar</BaseButton>
        </template>
      </BaseAlert>

      <!-- El empleado (DEC-173) no cambia las reglas del negocio: solo la ventana
           propia de su profesional, que es lo único que el API le deja guardar aquí. -->
      <div
        v-else-if="loadStatus !== 'loading' && isEmployeeProfile"
        key="own"
        class="booking-policy-page__own policy-ink"
      >
        <ProfessionalWindowPanel :shop-window="savedForm" own-only />
      </div>

      <div v-else-if="loadStatus !== 'loading'" key="ready" class="booking-policy-page__layout">
        <form class="booking-policy-page__form policy-ink" novalidate @submit.prevent="onSubmit">
          <div v-if="saveStatus === 'saved'" class="booking-policy-page__saved" role="status">
            <span class="booking-policy-page__saved-icon" aria-hidden="true">
              <svg viewBox="0 0 24 24" width="16" height="16" fill="none">
                <path d="M5 12.5l4.5 4.5L19 7.5" pathLength="1" />
              </svg>
            </span>
            <div>
              <p class="booking-policy-page__saved-title">Guardado</p>
              <p class="booking-policy-page__saved-copy">Los cambios se guardaron correctamente.</p>
            </div>
          </div>
          <BaseAlert
            v-if="saveStatus === 'validation-error'"
            variant="danger"
            title="No pudimos guardar los cambios"
            role="alert"
          >
            Revisa los valores: cada campo tiene un rango permitido.
          </BaseAlert>
          <BaseAlert
            v-if="saveStatus === 'version-conflict'"
            variant="warning"
            title="La configuración cambió"
            role="alert"
          >
            Esta configuración cambió desde que la abriste: otra persona u otra pestaña, o un
            guardado anterior que no llegó a confirmarse. Recarga para ver la versión vigente; no
            perdiste lo que escribiste, pero debes revisarlo contra los valores nuevos.
            <template #action>
              <BaseButton variant="secondary" type="button" @click="onReloadAfterConflict"
                >Recargar</BaseButton
              >
            </template>
          </BaseAlert>
          <BaseAlert
            v-if="saveStatus === 'network-error'"
            variant="warning"
            title="No pudimos conectar"
            role="alert"
          >
            Revisa tu conexión e inténtalo de nuevo. No perdiste lo que escribiste.
          </BaseAlert>
          <BaseAlert
            v-if="saveStatus === 'unexpected-error'"
            variant="danger"
            title="Ocurrió un error inesperado"
            role="alert"
          >
            Inténtalo de nuevo en unos segundos. No perdiste lo que escribiste.
          </BaseAlert>

          <!-- Ventana de reserva -->
          <SettingsPanel
            id="reserva-ventana"
            title="Ventana de reserva"
            description="Desde cuándo y hasta cuándo puede reservar un cliente, y cada cuánto se ofrece una franja."
            scope="shop"
            :scope-label="`Para ${v.allTheBusiness}`"
          >
            <div class="policy-grid">
              <BaseInput
                :model-value="form.minAdvanceMinutes"
                type="number"
                name="minAdvanceMinutes"
                label="Anticipación mínima (minutos)"
                hint="El cliente no puede reservar con menos anticipación que esto. 0 desactiva el mínimo."
                required
                :show-required-marker="false"
                :min="0"
                :max="1440"
                :disabled="saveStatus === 'saving'"
                :error="fieldErrors.minAdvanceMinutes"
                @update:model-value="(value) => onNumberFieldInput('minAdvanceMinutes', value)"
              />

              <BaseInput
                :model-value="form.maxAdvanceDays"
                type="number"
                name="maxAdvanceDays"
                label="Ventana máxima (días)"
                hint="El cliente no puede reservar más lejos en el futuro que esto."
                required
                :show-required-marker="false"
                :min="1"
                :max="90"
                :disabled="saveStatus === 'saving'"
                :error="fieldErrors.maxAdvanceDays"
                @update:model-value="(value) => onNumberFieldInput('maxAdvanceDays', value)"
              />
              <BaseInput
                :model-value="form.slotGridMinutes"
                type="number"
                name="slotGridMinutes"
                label="Rejilla de horarios (minutos)"
                hint="Cada cuántos minutos se ofrece una franja al cliente: de 1 a 60."
                required
                :show-required-marker="false"
                :min="1"
                :max="60"
                :disabled="saveStatus === 'saving'"
                :error="fieldErrors.slotGridMinutes"
                @update:model-value="onSlotGridInput"
                @input="capSlotGridField"
              />
            </div>
          </SettingsPanel>

          <!-- Ventana por profesional (DEC-169): carga y guarda por su cuenta;
               hereda la ventana del negocio YA guardada, no el borrador. -->
          <ProfessionalWindowPanel :shop-window="savedForm" />

          <!-- Cancelación del cliente -->
          <SettingsPanel
            id="reserva-cancelacion"
            title="Cancelación del cliente"
            description="Hasta cuándo puede cancelar por su cuenta y qué pasa si lo hace fuera de plazo."
            scope="shop"
            :scope-label="`Para ${v.allTheBusiness}`"
          >
            <BaseInput
              :model-value="form.cancellationDeadlineMinutes"
              type="number"
              name="cancellationDeadlineMinutes"
              label="Plazo de cancelación del cliente (minutos)"
              hint="Hasta cuántos minutos antes de la cita el cliente puede cancelar por su cuenta. 0 desactiva la cancelación propia del cliente."
              required
              :show-required-marker="false"
              :min="0"
              :max="10080"
              :disabled="saveStatus === 'saving'"
              :error="fieldErrors.cancellationDeadlineMinutes"
              @update:model-value="
                (value) => onNumberFieldInput('cancellationDeadlineMinutes', value)
              "
            />

            <fieldset class="policy-fieldset">
              <legend class="policy-field__label">Cancelación fuera de plazo</legend>
              <SwitchField
                :model-value="form.lateCancellationClientAllowed"
                label="El cliente puede cancelar vencido el plazo"
                :disabled="saveStatus === 'saving'"
                @update:model-value="onLateCancellationClientAllowedInput"
              />
              <SwitchField
                :model-value="form.lateCancellationReasonRequired"
                label="Esa cancelación exige un motivo"
                :disabled="saveStatus === 'saving'"
                @update:model-value="onLateCancellationReasonRequiredInput"
              />
              <p v-if="fieldErrors.lateCancellation" class="policy-field__error" role="alert">
                {{ fieldErrors.lateCancellation }}
              </p>
            </fieldset>
          </SettingsPanel>

          <!-- Autogestión del cliente (DEC-197) -->
          <SettingsPanel
            id="reserva-autogestion"
            title="Autogestión del cliente"
            description="Cuánto puede resolver el cliente por su cuenta antes de tener que contactarte."
            scope="shop"
            :scope-label="`Para ${v.allTheBusiness}`"
          >
            <BaseInput
              :model-value="form.clientRescheduleLimit ?? ''"
              type="number"
              name="clientRescheduleLimit"
              label="Cambios de hora por turno"
              hint="Cuántas veces puede el cliente cambiar la hora de un mismo turno. Vacío: sin límite. 0: no puede cambiarla."
              :min="0"
              :max="20"
              :disabled="saveStatus === 'saving'"
              :error="fieldErrors.clientRescheduleLimit"
              @update:model-value="(value) => onLimitFieldInput('clientRescheduleLimit', value)"
            />

            <fieldset class="policy-fieldset">
              <legend class="policy-field__label">Cancelación por cuenta del cliente</legend>
              <SwitchField
                :model-value="form.clientCancellationAllowed"
                label="El cliente puede cancelar por su cuenta"
                :disabled="saveStatus === 'saving'"
                @update:model-value="onClientCancellationAllowedInput"
              />
              <p v-if="!form.clientCancellationAllowed" class="policy-field__hint">
                Apagado, el cliente no ve la opción de cancelar: se le indica que contacte a
                {{ v.toTheBusiness }}.
              </p>
            </fieldset>

            <BaseInput
              v-if="form.clientCancellationAllowed"
              :model-value="form.clientCancellationLimit ?? ''"
              type="number"
              name="clientCancellationLimit"
              label="Cancelaciones por cliente en 30 días"
              hint="Máximo de veces que un mismo cliente puede cancelar en los últimos 30 días, a tiempo o tarde. Vacío: sin límite."
              :min="1"
              :max="20"
              :disabled="saveStatus === 'saving'"
              :error="fieldErrors.clientCancellationLimit"
              @update:model-value="(value) => onLimitFieldInput('clientCancellationLimit', value)"
            />
          </SettingsPanel>

          <div class="booking-policy-page__save">
            <SaveBar
              v-if="dirty || saveStatus === 'saving'"
              :summary="dirtySummary"
              :saving="saveStatus === 'saving'"
              @discard="onDiscard"
              @save="onSubmit"
            />
          </div>
        </form>

        <BookingPolicyPreview :policy="form" />
      </div>
    </ContentReveal>
  </section>
</template>

<style scoped>
/*
 * Reserva pública, v2 «La luz del día» (DEC-188): el lienzo y las superficies
 * son los del modo (Día o Noche); tarjetas con borde sutil; rótulos en tipo
 * oración y texto secundario. «Guardar» (SaveBar) es el único acento lleno.
 * Nada se anima al cargar; solo responden las acciones (guardar, cambiar).
 */
.booking-policy-page {
  --policy-width: 1040px;

  display: flex;
  flex-direction: column;
  gap: 24px;
  min-height: 100%;
  padding: 34px 32px 48px;
  color: var(--color-text-primary);
  /* Transparente: el lienzo del modo lo pone el cascarón. */
  background: transparent;
  box-sizing: border-box;
}

.booking-policy-page__header,
.booking-policy-page__state,
.booking-policy-page__layout,
.booking-policy-page__own,
.booking-policy-page > :deep(.base-alert),
.booking-policy-page__stage > :deep(.base-alert) {
  width: min(100%, var(--policy-width));
  margin-inline: auto;
}

/* Mismo h1 que la Agenda del día (DailyAgendaPage). */
.booking-policy-page__title {
  margin: 0;
  font-family: var(--font-display);
  font-size: var(--font-size-page-title);
  font-weight: 400;
  line-height: var(--font-size-page-title-line);
  letter-spacing: -0.005em;
  color: var(--color-text-primary);
}

.booking-policy-page__title--mobile {
  display: none;
}

.booking-policy-page__subtitle {
  margin: 4px 0 0;
  font-size: var(--font-size-body-sm);
  line-height: var(--font-size-body-sm-line);
  color: var(--color-text-secondary);
}

.booking-policy-page__state {
  display: flex;
  flex-direction: column;
  gap: 16px;
  color: var(--color-text-secondary);
}

.booking-policy-page__skeletons {
  display: flex;
  flex-direction: column;
  gap: 16px;
}

/* El esqueleto pulsa solo mientras carga (estado finito, sin rombos). */
.booking-policy-page__skeleton {
  display: block;
  height: 132px;
  background: var(--color-surface-muted);
  border-radius: var(--radius-lg);
  animation: policy-skeleton-pulse 1400ms ease-in-out infinite;
}

.booking-policy-page__own {
  display: flex;
  flex-direction: column;
  min-width: 0;
}

/* Formulario a la izquierda, vista previa fija a la derecha. */
.booking-policy-page__layout {
  display: grid;
  grid-template-columns: minmax(0, 1fr);
  gap: 24px;
  align-items: start;
}

@media (min-width: 1100px) {
  .booking-policy-page__layout {
    grid-template-columns: minmax(0, 1fr) 320px;
    gap: 32px;
  }
}

.booking-policy-page__form {
  display: flex;
  flex-direction: column;
  gap: 20px;
  min-width: 0;
}

.booking-policy-page__save {
  position: sticky;
  bottom: 16px;
  z-index: var(--layer-sticky);
}

/* Confirmación persistente de éxito: aparece con un fundido corto porque
   responde a «Guardar». */
.booking-policy-page__saved {
  display: flex;
  align-items: flex-start;
  gap: 14px;
  padding: 13px 16px;
  color: var(--color-success-text);
  background: var(--color-success-surface);
  border: var(--border-width-normal) solid var(--color-success-border);
  border-radius: var(--radius-lg);
  animation: policy-saved-enter var(--motion-duration-base) var(--motion-easing-standard) both;
}

.booking-policy-page__saved-icon {
  display: grid;
  flex: 0 0 auto;
  width: 18px;
  height: 18px;
  margin: 2px;
  place-items: center;
  border: var(--border-width-normal) solid currentColor;
  border-radius: 2px;
  rotate: 45deg;
}

.booking-policy-page__saved-icon svg {
  rotate: -45deg;
}

.booking-policy-page__saved-icon path {
  stroke: currentColor;
  stroke-width: 2.4;
  stroke-linecap: round;
  stroke-linejoin: round;
}

.booking-policy-page__saved-title,
.booking-policy-page__saved-copy {
  margin: 0;
}

.booking-policy-page__saved-title {
  font-size: var(--font-size-body-sm);
  font-weight: 600;
  line-height: 20px;
}

.booking-policy-page__saved-copy {
  font-size: 13px;
  line-height: 18px;
  color: var(--color-text-secondary);
}

/* --- Campos de una sección ------------------------------------------------- */

.policy-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 20px;
}

.policy-field,
.policy-fieldset {
  display: flex;
  flex-direction: column;
  gap: 10px;
  min-width: 0;
  padding: 0;
  margin: 0;
  border: none;
}

.policy-fieldset {
  gap: 14px;
}

.policy-field__label {
  padding: 0;
  color: var(--color-text-secondary);
  font-size: 13px;
  font-weight: 500;
  line-height: 18px;
}

.policy-field__hint {
  margin: -4px 0 0;
  max-width: 60ch;
  font-size: 13px;
  line-height: 18px;
  color: var(--color-text-secondary);
}

.policy-field__error {
  margin: 0;
  color: var(--color-danger-text);
  font-size: var(--font-size-caption);
  line-height: 18px;
}

/* Campos y botones: los compartidos v2 (BaseInput, BaseButton) sin repintar.
   `.policy-ink` ya no cambia el aspecto; solo fija el alto de los campos. */
.policy-ink :deep(.base-input) {
  height: 44px;
}

@keyframes policy-saved-enter {
  from {
    opacity: 0;
  }

  to {
    opacity: 1;
  }
}

@keyframes policy-skeleton-pulse {
  0%,
  100% {
    opacity: 0.6;
  }

  50% {
    opacity: 1;
  }
}

@media (max-width: 640px) {
  .booking-policy-page {
    gap: 16px;
    padding: 16px 16px 28px;
  }

  .booking-policy-page__title--desktop {
    display: none;
  }

  .booking-policy-page__title--mobile {
    display: inline;
  }

  .booking-policy-page__save {
    bottom: 8px;
  }

  .policy-grid {
    grid-template-columns: minmax(0, 1fr);
  }
}

@media (prefers-reduced-motion: reduce) {
  .booking-policy-page__skeleton,
  .booking-policy-page__saved {
    animation: none;
  }
}
</style>
