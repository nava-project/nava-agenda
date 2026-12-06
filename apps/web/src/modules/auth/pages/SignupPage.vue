<script setup lang="ts">
// Registro por invitación (issue #889, DEC-199; v2 en #893, DEC-201). Quien recibe el enlace
// `/registro/<token>` crea aquí su cuenta y su negocio en dos pasos: el formulario («Enviar
// código») y el código de 6 dígitos que llega al correo o al WhatsApp elegido; solo al verificarlo
// se crea la cuenta y se gasta el enlace. La página es dueña del estado: comprueba el enlace al
// entrar (un enlace usado, vencido o inexistente muestra el mismo aviso; uno vigente dice si crea
// una cuenta de empresa o de independiente, y la pantalla adapta sus textos), valida la forma en
// cliente —la política real de contraseña y el correo único los decide el servidor— y, al terminar,
// NO inicia sesión: ofrece «Iniciar sesión». El formulario no sale del navegador hasta enviar el
// código; el servidor no guarda nada de él antes de la verificación.
import { computed, nextTick, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import {
  AddressAutocomplete,
  BaseAlert,
  BaseButton,
  BaseInput,
  LocationPicker,
  PhoneField,
  SwitchField,
} from '@/shared/ui'
import { ADDRESS_MAX_LENGTH, normalizeAddress, validateAddress } from '@/shared/model/address'
import { isMapAvailable } from '@/shared/model/mapEmbed'
import { roundPoint, type LatLng } from '@/shared/model/mapPicker'
import type { PlaceSelection } from '@/shared/model/placesAutocomplete'
import { DEFAULT_PHONE_COUNTRY, composePhone, phoneParts } from '@/shared/model/phoneCountries'
import {
  BRAND_ACCENTS,
  DEFAULT_BRAND_ACCENT,
  type BrandAccentKey,
} from '@/shared/model/brandPalette'
import {
  LOGO_ACCEPT_ATTRIBUTE,
  prepareLogo,
  type PrepareLogoFailure,
} from '@/shared/model/prepareLogo'
import AuthSplitLayout from '../components/AuthSplitLayout.vue'
import PasswordStrengthMeter from '../components/PasswordStrengthMeter.vue'
import SignupCodeStep from '../components/SignupCodeStep.vue'
import {
  checkSignupLink,
  registerWithInvite,
  requestSignupCode,
  type SignupAccountType,
  type SignupChannel,
} from '../api/signupApi'
import { notifyConnectionLost, notifyUnexpectedError } from '../model/authFeedback'
import {
  normalizeRecoveryPhone,
  validateNewPassword,
  validateRecoveryCode,
  validateRecoveryEmail,
  validateRecoveryPhone,
} from '../validation/recoveryValidation'

const props = defineProps<{ token: string }>()
const router = useRouter()

type Stage = 'checking' | 'form' | 'code' | 'gone' | 'busy-link' | 'done'
const stage = ref<Stage>('checking')
const submitting = ref(false)

// Del enlace: qué cuenta crea y por dónde puede llegar el código.
const accountType = ref<SignupAccountType>('empresa')
const channels = ref<SignupChannel[]>(['email'])

const COPY = {
  empresa: {
    tagline: 'Tu negocio, listo para recibir reservas.',
    title: 'Crea tu cuenta',
    lead: 'Registra tu negocio y a tu equipo en Nava Agenda. Te toma un par de minutos.',
    legend: 'Tu negocio (opcional)',
    businessLabel: 'Nombre del negocio',
    businessHint: 'Si lo dejas vacío usamos «Negocio de» y tu nombre.',
    doneLead:
      'Ya puedes entrar con tu correo y tu contraseña. Tu enlace público de reservas se activa en',
    doneTail: 'Configuración › Enlace',
  },
  independiente: {
    tagline: 'Tu agenda, a tu manera.',
    title: 'Crea tu cuenta',
    lead: 'Tu agenda para trabajar por tu cuenta: tus turnos, tus servicios y tu enlace de reservas.',
    legend: 'Tu marca (opcional)',
    businessLabel: 'Nombre con el que te encuentran',
    businessHint: 'Si lo dejas vacío usamos «Negocio de» y tu nombre.',
    doneLead:
      'Tu perfil de profesional ya está creado. Entra con tu correo y tu contraseña, agrega tus servicios y tu horario, y activa tu enlace público en',
    doneTail: 'Configuración › Enlace',
  },
} as const
const copy = computed(() => COPY[accountType.value])

const PLACE_OPTIONS = [
  { value: 'yes', label: 'Sí', hint: 'Mostraré mi dirección y un mapa' },
  { value: 'no', label: 'No', hint: 'Sin dirección ni mapa por ahora' },
] as const

const form = reactive({
  email: '',
  fullName: '',
  password: '',
  passwordConfirmation: '',
  businessName: '',
  brandAccent: DEFAULT_BRAND_ACCENT as BrandAccentKey,
  channel: 'email' as SignupChannel,
})
const phoneCountryIso = ref(DEFAULT_PHONE_COUNTRY)
const phoneNational = ref('')
const phone = computed(() =>
  phoneNational.value === '' ? '' : composePhone(phoneCountryIso.value, phoneNational.value),
)

const errors = reactive<{
  email?: string
  phone?: string
  fullName?: string
  password?: string
  passwordConfirmation?: string
  placeAnswer?: string
  address?: string
}>({})
const attempted = ref(false)
const confirmTouched = ref(false)
const formError = ref('')
const emailTaken = ref(false)

// ── Lugar de atención (solo la cuenta independiente, DEC-202) ───────────────────────────────────
// La misma dirección, el mismo mapa y las mismas reglas que Configuración › Ubicación; aquí se
// guardan junto con el negocio al crear la cuenta. «No» deja el negocio sin lugar que mostrar
// (la reserva pública no muestra «Dónde estamos») y se activa luego en Configuración. El domicilio
// es un interruptor aparte: no depende de tener o no un lugar.
const isIndependent = computed(() => accountType.value === 'independiente')
const place = reactive({
  /** Sin opción preseleccionada: la respuesta es obligatoria. */
  answer: null as 'yes' | 'no' | null,
  address: '',
  /** Punto marcado a mano o elegido en una sugerencia (DEC-170). */
  pin: null as LatLng | null,
  /** Punto que el servidor ubicó al enviar el código, válido solo para la dirección con que se pidió. */
  resolved: null as { address: string; point: LatLng } | null,
  offersHomeService: false,
})
const mapAvailable = isMapAvailable()

/** El punto que viaja: el marcado a mano, o el que el servidor ya ubicó para esta misma dirección. */
function currentPoint(): LatLng | null {
  if (place.pin) return place.pin
  const address = normalizeAddress(place.address)
  return place.resolved && place.resolved.address === address ? place.resolved.point : null
}

const locationPickerValue = computed<PlaceSelection | null>(() => {
  const point = place.pin ?? currentPoint()
  return point ? { address: normalizeAddress(place.address) || 'Tu lugar', ...point } : null
})

function validatePlace() {
  errors.placeAnswer = undefined
  errors.address = undefined
  if (!isIndependent.value) return
  if (place.answer === null) {
    errors.placeAnswer = 'Elige si tienes un lugar donde atiendes que quieras mostrar.'
  } else if (place.answer === 'yes') {
    errors.address =
      normalizeAddress(place.address) === ''
        ? 'Escribe la dirección de tu lugar de atención.'
        : validateAddress(place.address, place.pin)
  }
}

function onPlaceAnswer() {
  emailTaken.value = false
  if (attempted.value) validatePlace()
}

function onAddressInput(value: string | number) {
  place.address = String(value)
  if (attempted.value) validatePlace()
  else errors.address = undefined
}

// Una sugerencia (por nombre o dirección) ya escribió su texto en el campo (`update:text`); aquí solo
// queda su punto, que centra el mapa. La persona puede corregir el texto y ajustar el pin.
function onPlaceChosen(selection: PlaceSelection | null) {
  if (!selection) return
  place.pin = roundPoint(selection)
}

function onPinMoved(selection: PlaceSelection) {
  place.pin = roundPoint(selection)
}

// El aviso del servidor vive arriba del formulario; quien pulsó «Enviar código» abajo no lo vería.
watch(formError, async (message) => {
  if (!message) return
  await nextTick()
  document
    .getElementById('signup-form-error')
    ?.scrollIntoView?.({ block: 'center', behavior: 'smooth' })
})

// Logo opcional: se reduce en el navegador (como en Configuración) y viaja con el formulario.
const logoBlob = ref<Blob | null>(null)
const logoPreview = ref<string | null>(null)
const logoStatus = ref('')
const logoFailed = ref(false)
const logoInput = ref<HTMLInputElement | null>(null)

const LOGO_MESSAGES: Record<PrepareLogoFailure, string> = {
  'unsupported-type': 'Ese archivo no es una imagen PNG, JPG o WebP.',
  'too-large': 'La imagen es demasiado pesada. Prueba con una más liviana (menos de 12 MB).',
  'too-small': 'La imagen es muy pequeña. Elige una de al menos 32 × 32 píxeles.',
  unreadable: 'No pudimos leer esa imagen. Prueba con otra.',
}

function clearLogo() {
  if (logoPreview.value) URL.revokeObjectURL(logoPreview.value)
  logoPreview.value = null
  logoBlob.value = null
}

async function onLogoPicked(event: Event) {
  const input = event.target as HTMLInputElement
  const file = input.files?.[0]
  input.value = ''
  if (!file) return
  logoFailed.value = false
  logoStatus.value = 'Preparando el logo…'
  const prepared = await prepareLogo(file)
  if (prepared.kind === 'error') {
    logoFailed.value = true
    logoStatus.value = LOGO_MESSAGES[prepared.reason]
    return
  }
  clearLogo()
  logoBlob.value = prepared.blob
  logoPreview.value = prepared.previewUrl
  logoStatus.value = 'Logo listo.'
}

function removeLogo() {
  clearLogo()
  logoStatus.value = 'Logo quitado.'
  logoFailed.value = false
}

// La confirmación se compara en vivo en cuanto la persona la toca, y al enviar siempre.
function confirmationError(): string | undefined {
  if (!form.passwordConfirmation) return 'Confirma tu contraseña.'
  if (form.passwordConfirmation !== form.password) return 'Las contraseñas no coinciden.'
  return undefined
}

function validate() {
  errors.email = validateRecoveryEmail(form.email)
  errors.phone = validateRecoveryPhone(phone.value)
  errors.fullName = form.fullName.trim() ? undefined : 'Escribe tu nombre.'
  errors.password = validateNewPassword(form.password, form.email)
  errors.passwordConfirmation = confirmationError()
  validatePlace()
  return (
    !errors.email &&
    !errors.phone &&
    !errors.fullName &&
    !errors.password &&
    !errors.passwordConfirmation &&
    !errors.placeAnswer &&
    !errors.address
  )
}

function onInput() {
  emailTaken.value = false
  if (attempted.value) validate()
  else if (confirmTouched.value) errors.passwordConfirmation = confirmationError()
}

function onConfirmInput() {
  confirmTouched.value = true
  errors.passwordConfirmation = confirmationError()
}

// ── Código ──────────────────────────────────────────────────────────────────
const code = ref('')
const codeError = ref('')
const codeNote = ref('')
const resending = ref(false)
const resendRemaining = ref(0)
const resendTotal = ref(60)
const cooldownRound = ref(0)
let cooldownTimer: ReturnType<typeof setInterval> | undefined

function stopCooldown() {
  if (cooldownTimer) clearInterval(cooldownTimer)
  cooldownTimer = undefined
}

function startCooldown(seconds: number) {
  stopCooldown()
  resendTotal.value = seconds
  resendRemaining.value = seconds
  cooldownRound.value += 1
  cooldownTimer = setInterval(() => {
    resendRemaining.value = Math.max(0, resendRemaining.value - 1)
    if (resendRemaining.value === 0) stopCooldown()
  }, 1_000)
}

// El número se muestra legible («+57 310 999 8877»), como en el resto de la app; viaja en E.164.
const destination = computed(() => {
  if (form.channel !== 'whatsapp') return form.email.trim()
  const e164 = normalizeRecoveryPhone(phone.value)
  const parts = phoneParts(e164)
  return parts ? `${parts.dial} ${parts.national}` : e164
})

function currentForm() {
  return {
    email: form.email,
    phone: normalizeRecoveryPhone(phone.value),
    fullName: form.fullName,
    password: form.password,
    passwordConfirmation: form.passwordConfirmation,
    businessName: form.businessName,
    brandAccent: form.brandAccent,
    logo: logoBlob.value,
    channel: form.channel,
    location: isIndependent.value
      ? {
          hasPlace: place.answer === 'yes',
          address: place.answer === 'yes' ? normalizeAddress(place.address) : '',
          point: place.answer === 'yes' ? currentPoint() : null,
          offersHomeService: place.offersHomeService,
        }
      : undefined,
  }
}

/**
 * Un rechazo del servidor sobre la dirección (no se pudo ubicar, el mapa no responde, muy larga) se
 * muestra en su campo; los demás, arriba del formulario. El servidor responde un solo texto sin
 * campo, y todos los de dirección la nombran.
 */
async function showValidationDetail(detail: string | undefined) {
  if (isIndependent.value && place.answer === 'yes' && detail && /direcci[oó]n/i.test(detail)) {
    errors.address = detail
    await nextTick()
    document.querySelector<HTMLElement>('.signup-form input[name="address"]')?.focus()
    return
  }
  formError.value = detail ?? 'Revisa los datos: alguno no tiene un formato válido.'
}

async function loadLink() {
  stage.value = 'checking'
  const outcome = await checkSignupLink(props.token)
  switch (outcome.kind) {
    case 'valid':
      accountType.value = outcome.accountType
      channels.value = outcome.channels
      if (!outcome.channels.includes(form.channel)) form.channel = 'email'
      stage.value = 'form'
      return
    case 'gone':
      stage.value = 'gone'
      return
    case 'rate-limited':
      stage.value = 'busy-link'
      return
    case 'network-error':
      stage.value = 'busy-link'
      notifyConnectionLost(() => void loadLink())
      return
    default:
      stage.value = 'busy-link'
      notifyUnexpectedError()
  }
}

function backToForm() {
  stopCooldown()
  resendRemaining.value = 0
  code.value = ''
  codeError.value = ''
  codeNote.value = ''
  stage.value = 'form'
}

/** Pide el código: lo usan «Enviar código» y «Reenviar». Devuelve si el código quedó enviado. */
async function sendCode(fromResend: boolean): Promise<boolean> {
  const outcome = await requestSignupCode(props.token, currentForm())
  switch (outcome.kind) {
    case 'sent':
      // El punto que ubicó el servidor viaja de vuelta al verificar: la dirección no se ubica dos veces.
      if (outcome.point) {
        place.resolved = { address: normalizeAddress(place.address), point: outcome.point }
      }
      startCooldown(outcome.resendInSeconds)
      return true
    case 'gone':
      stage.value = 'gone'
      return false
    case 'email-taken':
      backToForm()
      emailTaken.value = true
      errors.email = 'Ya existe una cuenta con ese correo. Usa otro correo o inicia sesión.'
      await nextTick()
      document.querySelector<HTMLElement>('.signup-form input[name="email"]')?.focus()
      return false
    case 'validation-error':
      if (fromResend) backToForm()
      await showValidationDetail(outcome.detail)
      return false
    case 'rate-limited':
      if (fromResend) {
        startCooldown(outcome.retryAfterSeconds)
        codeNote.value = ''
        codeError.value = 'Pediste demasiados códigos. Espera un momento antes de pedir otro.'
      } else {
        formError.value = `Pediste demasiados códigos. Espera ${outcome.retryAfterSeconds} segundos e inténtalo de nuevo.`
      }
      return false
    case 'unavailable':
      formError.value = 'No pudimos enviar el código. Inténtalo de nuevo en un momento.'
      if (fromResend) codeError.value = formError.value
      return false
    case 'network-error':
      notifyConnectionLost(() => void (fromResend ? onResend() : onSubmit()))
      return false
    case 'unexpected-error':
      notifyUnexpectedError(outcome.requestId)
      return false
  }
}

async function onSubmit() {
  if (submitting.value) return
  attempted.value = true
  formError.value = ''
  if (!validate()) {
    await Promise.resolve()
    document.querySelector<HTMLElement>('.signup-form [aria-invalid="true"]')?.focus()
    return
  }
  submitting.value = true
  const sent = await sendCode(false)
  submitting.value = false
  if (!sent) return
  code.value = ''
  codeError.value = ''
  codeNote.value = ''
  stage.value = 'code'
  await nextTick()
  document.querySelector<HTMLElement>('.code-step input')?.focus()
}

async function onResend() {
  if (resending.value || resendRemaining.value > 0) return
  resending.value = true
  codeError.value = ''
  const sent = await sendCode(true)
  resending.value = false
  if (!sent) return
  code.value = ''
  codeNote.value = 'Te enviamos otro código. El anterior ya no sirve.'
}

function onCodeInput(value: string) {
  code.value = value
  if (codeError.value) codeError.value = ''
  if (codeNote.value) codeNote.value = ''
}

async function onVerify() {
  if (submitting.value) return
  const invalid = validateRecoveryCode(code.value)
  if (invalid) {
    codeError.value = invalid
    return
  }
  submitting.value = true
  const outcome = await registerWithInvite(props.token, currentForm(), code.value)
  submitting.value = false
  switch (outcome.kind) {
    case 'created':
      // Nada de la contraseña queda en memoria de la página.
      form.password = ''
      form.passwordConfirmation = ''
      code.value = ''
      stopCooldown()
      stage.value = 'done'
      return
    case 'gone':
      stage.value = 'gone'
      return
    case 'email-taken':
      backToForm()
      emailTaken.value = true
      errors.email = 'Ya existe una cuenta con ese correo. Usa otro correo o inicia sesión.'
      await nextTick()
      document.querySelector<HTMLElement>('.signup-form input[name="email"]')?.focus()
      return
    case 'code-wrong':
      codeError.value = 'El código no es correcto. Revísalo e inténtalo de nuevo.'
      return
    case 'code-expired':
      codeError.value = 'Ese código venció o ya no sirve. Pide uno nuevo.'
      return
    case 'code-locked':
      code.value = ''
      codeError.value = 'Agotaste los intentos con ese código. Pide uno nuevo.'
      return
    case 'validation-error':
      backToForm()
      await showValidationDetail(outcome.detail)
      return
    case 'rate-limited':
      codeError.value = 'Demasiados intentos. Espera unos minutos e inténtalo de nuevo.'
      return
    case 'network-error':
      notifyConnectionLost(() => void onVerify())
      return
    case 'unexpected-error':
      notifyUnexpectedError(outcome.requestId)
  }
}

onMounted(() => void loadLink())
onBeforeUnmount(() => {
  clearLogo()
  stopCooldown()
})

const goToLogin = () => void router.push({ name: 'acceso' })
</script>

<template>
  <AuthSplitLayout class="signup-page" :tagline="copy.tagline">
    <!-- Comprobando el enlace -->
    <div v-if="stage === 'checking'" class="au-head" role="status" aria-live="polite">
      <h1 class="au-title">Preparando tu registro…</h1>
    </div>

    <!-- Enlace usado, vencido o inexistente: un solo mensaje, sin distinguir la causa. -->
    <div v-else-if="stage === 'gone'" class="signup-gone">
      <div class="au-head">
        <h1 class="au-title" tabindex="-1">Este enlace ya no está disponible</h1>
        <p class="au-lead">
          Puede que ya se haya usado o que haya vencido. Pide uno nuevo a quien te lo envió.
        </p>
      </div>
      <p class="au-links">
        <a class="au-link" href="/acceso">Ya tengo cuenta: iniciar sesión</a>
      </p>
    </div>

    <div v-else-if="stage === 'busy-link'" class="signup-gone">
      <div class="au-head">
        <h1 class="au-title">No pudimos comprobar tu enlace</h1>
        <p class="au-lead">Inténtalo de nuevo en unos minutos.</p>
      </div>
      <BaseButton variant="secondary" size="lg" @click="loadLink">Reintentar</BaseButton>
    </div>

    <!-- Éxito: no se inicia sesión sola. -->
    <div v-else-if="stage === 'done'" class="signup-done" role="status">
      <div class="au-head">
        <h1 class="au-title" tabindex="-1">Tu cuenta está lista</h1>
        <p class="au-lead">
          {{ copy.doneLead }}
          <strong>{{ copy.doneTail }}</strong
          >.
        </p>
      </div>
      <BaseButton variant="primary" size="lg" class="signup-done__login" @click="goToLogin">
        Iniciar sesión
      </BaseButton>
    </div>

    <!-- Paso 2: el código -->
    <template v-else-if="stage === 'code'">
      <div class="au-head">
        <h1 class="au-title">
          Confirma tu {{ form.channel === 'whatsapp' ? 'número' : 'correo' }}
        </h1>
        <p class="au-lead">Escribe el código para terminar de crear tu cuenta.</p>
      </div>
      <SignupCodeStep
        :channel="form.channel"
        :destination="destination"
        :code="code"
        :error="codeError"
        :note="codeNote"
        :verifying="submitting"
        :resending="resending"
        :resend-remaining="resendRemaining"
        :resend-total="resendTotal"
        :cooldown-round="cooldownRound"
        @update:code="onCodeInput"
        @submit="onVerify"
        @resend="onResend"
        @change-contact="backToForm"
      />
    </template>

    <!-- Paso 1: el formulario -->
    <template v-else>
      <div class="au-head">
        <h1 class="au-title">{{ copy.title }}</h1>
        <p class="au-lead">{{ copy.lead }}</p>
      </div>

      <BaseAlert
        v-if="formError"
        id="signup-form-error"
        variant="danger"
        title="No pudimos continuar"
      >
        {{ formError }}
      </BaseAlert>

      <form class="signup-form au-form" novalidate @submit.prevent="onSubmit">
        <BaseInput
          v-model="form.email"
          type="email"
          name="email"
          label="Correo"
          autocomplete="username"
          placeholder="tu-correo@ejemplo.com"
          required
          :show-required-marker="false"
          :disabled="submitting"
          :error="errors.email"
          @update:model-value="onInput"
        />

        <PhoneField
          v-model:country="phoneCountryIso"
          v-model:national="phoneNational"
          name="phone"
          label="Teléfono"
          tone="paper"
          required
          :show-required-marker="false"
          :disabled="submitting"
          :error="errors.phone"
          @update:national="onInput"
        />

        <BaseInput
          v-model="form.fullName"
          name="fullName"
          label="Tu nombre"
          autocomplete="name"
          placeholder="Nombre y apellido"
          :maxlength="120"
          required
          :show-required-marker="false"
          :disabled="submitting"
          :error="errors.fullName"
          @update:model-value="onInput"
        />

        <BaseInput
          v-model="form.password"
          type="password"
          name="password"
          label="Contraseña"
          autocomplete="new-password"
          hint="Entre 10 y 128 caracteres; no puede ser igual a tu correo."
          :maxlength="128"
          required
          :show-required-marker="false"
          :disabled="submitting"
          :error="errors.password"
          @update:model-value="onInput"
        />
        <PasswordStrengthMeter :password="form.password" :email="form.email" />

        <BaseInput
          v-model="form.passwordConfirmation"
          type="password"
          name="passwordConfirmation"
          label="Confirmar contraseña"
          autocomplete="new-password"
          :maxlength="128"
          required
          :show-required-marker="false"
          :disabled="submitting"
          :error="errors.passwordConfirmation"
          @update:model-value="onConfirmInput"
        />

        <fieldset class="signup-optional">
          <legend class="signup-optional__legend">{{ copy.legend }}</legend>
          <BaseInput
            v-model="form.businessName"
            name="businessName"
            :label="copy.businessLabel"
            autocomplete="organization"
            placeholder="Como lo verán tus clientes"
            :hint="copy.businessHint"
            :maxlength="120"
            :disabled="submitting"
          />

          <div class="signup-logo">
            <span class="signup-logo__label">Logo</span>
            <div class="signup-logo__row">
              <span class="signup-logo__frame" aria-hidden="true">
                <img v-if="logoPreview" :src="logoPreview" alt="" />
                <span v-else>·</span>
              </span>
              <input
                ref="logoInput"
                class="signup-logo__input"
                type="file"
                name="logo"
                :accept="LOGO_ACCEPT_ATTRIBUTE"
                tabindex="-1"
                aria-label="Elegir logo"
                :disabled="submitting"
                @change="onLogoPicked"
              />
              <BaseButton
                type="button"
                variant="secondary"
                :disabled="submitting"
                @click="logoInput?.click()"
              >
                {{ logoBlob ? 'Cambiar logo' : 'Elegir logo' }}
              </BaseButton>
              <button
                v-if="logoBlob"
                type="button"
                class="au-link signup-logo__remove"
                :disabled="submitting"
                @click="removeLogo"
              >
                Quitar
              </button>
            </div>
            <p
              class="signup-logo__status"
              :class="{ 'signup-logo__status--error': logoFailed }"
              aria-live="polite"
            >
              {{ logoStatus || 'PNG o JPG; se ajusta solo.' }}
            </p>
          </div>

          <div class="signup-accent" role="radiogroup" aria-labelledby="signup-accent-label">
            <span id="signup-accent-label" class="signup-logo__label">Color de acento</span>
            <div class="signup-accent__list">
              <label
                v-for="accent in BRAND_ACCENTS"
                :key="accent.key"
                class="signup-accent__option"
                :class="{ 'signup-accent__option--selected': form.brandAccent === accent.key }"
              >
                <input
                  v-model="form.brandAccent"
                  class="signup-accent__radio"
                  type="radio"
                  name="brandAccent"
                  :value="accent.key"
                  :disabled="submitting"
                />
                <span
                  class="signup-accent__gem"
                  :style="{ '--swatch': accent.ivory }"
                  aria-hidden="true"
                />
                <span class="signup-accent__name">{{ accent.label }}</span>
              </label>
            </div>
          </div>
        </fieldset>

        <!-- Lugar de atención del independiente (DEC-202): misma dirección y mapa que Configuración. -->
        <fieldset v-if="isIndependent" class="signup-optional signup-place">
          <legend class="signup-optional__legend">Dónde atiendes</legend>

          <div class="signup-place__question">
            <span id="signup-place-label" class="signup-logo__label"
              >¿Tienes un lugar donde atiendes que quieras mostrar?</span
            >
            <div
              class="signup-channel__list"
              role="radiogroup"
              aria-labelledby="signup-place-label"
              :aria-describedby="errors.placeAnswer ? 'signup-place-error' : undefined"
            >
              <label
                v-for="option in PLACE_OPTIONS"
                :key="option.value"
                class="signup-channel__option"
                :class="{ 'signup-channel__option--selected': place.answer === option.value }"
              >
                <input
                  v-model="place.answer"
                  class="signup-channel__radio"
                  type="radio"
                  name="hasPlace"
                  :value="option.value"
                  :disabled="submitting"
                  :aria-invalid="errors.placeAnswer ? 'true' : undefined"
                  @change="onPlaceAnswer"
                />
                <span class="signup-channel__name">{{ option.label }}</span>
                <span class="signup-channel__hint">{{ option.hint }}</span>
              </label>
            </div>
            <p
              v-if="errors.placeAnswer"
              id="signup-place-error"
              class="signup-place__error"
              role="alert"
            >
              {{ errors.placeAnswer }}
            </p>
          </div>

          <template v-if="place.answer === 'yes'">
            <AddressAutocomplete
              :model-value="null"
              :text="place.address"
              name="address"
              label="Dirección de tu lugar"
              hint="Escribe la dirección o el nombre de tu lugar y elige una sugerencia; luego ajusta el pin en el mapa."
              :maxlength="ADDRESS_MAX_LENGTH"
              :show-map="false"
              :clear-on-input="false"
              :disabled="submitting"
              :error="errors.address"
              @update:text="onAddressInput"
              @update:model-value="onPlaceChosen"
            />
            <p class="signup-place__note">
              La dirección es pública: cualquiera que abra tu enlace de reservas puede verla.
            </p>
            <LocationPicker
              v-if="mapAvailable"
              :model-value="locationPickerValue"
              label="Ubicación en el mapa"
              hint="Mueve el mapa hasta que el pin quede sobre la puerta de tu lugar. Así lo verán tus clientes al reservar."
              :disabled="submitting"
              @update:model-value="onPinMoved"
            />
          </template>
          <p v-else-if="place.answer === 'no'" class="signup-place__note">
            Tu enlace de reservas no mostrará dirección ni mapa. Puedes activarlos cuando quieras en
            Configuración › Ubicación.
          </p>

          <SwitchField
            v-model="place.offersHomeService"
            label="Atiendo a domicilio"
            :hint="
              place.offersHomeService
                ? 'Al reservar, tus clientes podrán elegir «a domicilio» e indicar su dirección con un mapa.'
                : 'Apagado: todos los turnos son en tu lugar. Lo cambias cuando quieras en Configuración.'
            "
            :disabled="submitting"
          />
        </fieldset>

        <!-- Cómo recibir el código: solo se pregunta si hay más de un canal. -->
        <fieldset v-if="channels.length > 1" class="signup-channel">
          <legend class="signup-channel__legend">¿Dónde quieres recibir tu código?</legend>
          <div class="signup-channel__list">
            <label
              v-for="option in channels"
              :key="option"
              class="signup-channel__option"
              :class="{ 'signup-channel__option--selected': form.channel === option }"
            >
              <input
                v-model="form.channel"
                class="signup-channel__radio"
                type="radio"
                name="channel"
                :value="option"
                :disabled="submitting"
              />
              <span class="signup-channel__name">{{
                option === 'email' ? 'Correo' : 'WhatsApp'
              }}</span>
              <span class="signup-channel__hint">
                {{ option === 'email' ? 'A tu correo' : 'A tu teléfono' }}
              </span>
            </label>
          </div>
        </fieldset>
        <p v-else class="signup-channel__only">
          Te enviaremos un código de 6 dígitos a tu correo para confirmar que es tuyo.
        </p>

        <BaseButton
          type="submit"
          variant="primary"
          size="lg"
          :loading="submitting"
          loading-label="Enviando el código…"
          :disabled="submitting"
        >
          {{ submitting ? 'Enviando el código…' : 'Enviar código' }}
        </BaseButton>
      </form>

      <p class="au-links">
        <a class="au-link" href="/acceso">Ya tengo cuenta</a>
      </p>
    </template>
  </AuthSplitLayout>
</template>

<style scoped>
.signup-gone,
.signup-done {
  display: flex;
  flex-direction: column;
  gap: var(--space-5);
}

.signup-optional {
  display: flex;
  flex-direction: column;
  gap: var(--space-5);
  min-width: 0;
  padding: var(--space-5) 0 0;
  margin: 0;
  border: 0;
  border-top: var(--border-width-normal) solid var(--color-border-subtle, rgb(128 128 128 / 30%));
}

.signup-optional__legend {
  padding: 0 var(--space-3) 0 0;
  font-size: 14px;
  font-weight: 600;
  color: var(--color-text-secondary);
}

.signup-logo,
.signup-accent {
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
}

.signup-logo__label {
  font-size: 14px;
  font-weight: 600;
  color: var(--color-text-primary);
}

.signup-logo__row {
  display: flex;
  flex-wrap: wrap;
  gap: var(--space-3);
  align-items: center;
}

.signup-logo__row :deep(.base-button) {
  width: auto;
  min-width: 0;
}

.signup-logo__remove {
  min-height: 44px;
}

/* El teléfono se ve como los demás campos de la pantalla: mismo alto (52 px), filete
   uniforme sin la línea base de énfasis del campo compartido, y el mismo foco. */
.signup-form :deep(.phone-field__row) {
  height: 52px;
  border: var(--border-width-normal) solid var(--color-border-control);
}

.signup-form :deep(.phone-field__row:hover) {
  border-color: var(--color-text-primary);
}

.signup-form :deep(.phone-field__row:focus-within) {
  border-color: var(--color-focus);
}

.signup-form :deep(.phone-field__row--invalid),
.signup-form :deep(.phone-field__row--invalid:hover) {
  border-color: var(--color-danger-border);
}

.signup-logo__frame {
  display: grid;
  place-items: center;
  width: 56px;
  height: 56px;
  overflow: hidden;
  font-size: 22px;
  color: var(--color-text-secondary);
  background: var(--color-surface-strong, transparent);
  border: var(--border-width-normal) solid var(--color-border-subtle, rgb(128 128 128 / 30%));
  border-radius: var(--radius-md);
}

.signup-logo__frame img {
  width: 100%;
  height: 100%;
  object-fit: contain;
}

/* El selector nativo queda fuera de la vista; el botón lo abre y conserva el teclado. */
.signup-logo__input {
  position: absolute;
  width: 1px;
  height: 1px;
  overflow: hidden;
  clip-path: inset(50%);
}

.signup-logo__status {
  margin: 0;
  font-size: 13px;
  line-height: 18px;
  color: var(--color-text-secondary);
}

.signup-logo__status--error {
  color: var(--color-danger-on-surface, var(--color-text-primary));
}

.signup-accent__list {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: var(--space-2);
}

.signup-accent__option {
  position: relative;
  display: flex;
  flex-direction: column;
  gap: 4px;
  align-items: center;
  min-height: 72px;
  padding: 10px 4px;
  cursor: pointer;
  border: var(--border-width-normal) solid transparent;
  border-radius: var(--radius-md);
}

.signup-accent__option--selected {
  background: var(--color-surface-strong, transparent);
  border-color: var(--color-text-primary);
}

.signup-accent__option:focus-within {
  outline: 2px solid var(--color-text-primary);
  outline-offset: 2px;
}

.signup-accent__radio {
  position: absolute;
  inset: 0;
  z-index: 1;
  margin: 0;
  cursor: pointer;
  opacity: 0;
}

.signup-accent__gem {
  width: 22px;
  height: 22px;
  margin: 6px 0 4px;
  background: var(--swatch);
  border-radius: 3px;
  box-shadow: inset 0 0 0 1px rgb(255 255 255 / 22%);
  transform: rotate(45deg);
}

.signup-accent__name {
  font-size: 13px;
  color: var(--color-text-primary);
}

.signup-done__login {
  align-self: stretch;
}

/* Cómo recibir el código: dos tarjetas con el mismo lenguaje que el color de acento. */
.signup-channel {
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
  min-width: 0;
  padding: 0;
  margin: 0;
  border: 0;
}

.signup-channel__legend {
  padding: 0;
  margin-bottom: var(--space-2);
  font-size: 14px;
  font-weight: 600;
  color: var(--color-text-primary);
}

.signup-channel__list {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: var(--space-2);
}

.signup-channel__option {
  position: relative;
  display: flex;
  flex-direction: column;
  gap: 2px;
  min-height: 64px;
  padding: 12px 14px;
  cursor: pointer;
  border: var(--border-width-normal) solid var(--color-border-control);
  border-radius: var(--radius-md);
}

.signup-channel__option--selected {
  background: var(--color-surface-strong, transparent);
  border-color: var(--color-text-primary);
}

.signup-channel__option:focus-within {
  outline: 2px solid var(--color-text-primary);
  outline-offset: 2px;
}

.signup-channel__radio {
  position: absolute;
  inset: 0;
  z-index: 1;
  margin: 0;
  cursor: pointer;
  opacity: 0;
}

.signup-channel__name {
  font-size: 15px;
  font-weight: 600;
  color: var(--color-text-primary);
}

.signup-place {
  gap: var(--space-5);
}

.signup-place__question {
  display: flex;
  flex-direction: column;
  gap: var(--space-3);
}

.signup-place__note {
  margin: 0;
  font-size: 13px;
  line-height: 18px;
  color: var(--color-text-secondary);
}

.signup-place__error {
  margin: 0;
  font-size: 13px;
  line-height: 18px;
  color: var(--color-danger-action);
}

.signup-channel__hint,
.signup-channel__only {
  font-size: 13px;
  line-height: 18px;
  color: var(--color-text-secondary);
}

.signup-channel__only {
  margin: 0;
}
</style>
