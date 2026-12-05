<script setup lang="ts">
// Registro por invitación (issue #889, DEC-199). Quien recibe el enlace `/registro/<token>`
// crea aquí su cuenta de dueño y su negocio. La página es dueña del estado: comprueba el
// enlace al entrar (un enlace usado, vencido o inexistente muestra el mismo aviso), valida
// la forma en cliente —la política real de contraseña y el correo único los decide el
// servidor— y, al terminar, NO inicia sesión: ofrece «Iniciar sesión» y recuerda que el
// enlace público se activa en Configuración › Enlace.
import { computed, onBeforeUnmount, onMounted, reactive, ref } from 'vue'
import { useRouter } from 'vue-router'
import { BaseAlert, BaseButton, BaseInput, PhoneField } from '@/shared/ui'
import { DEFAULT_PHONE_COUNTRY, composePhone } from '@/shared/model/phoneCountries'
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
import { checkSignupLink, registerWithInvite } from '../api/signupApi'
import { notifyConnectionLost, notifyUnexpectedError } from '../model/authFeedback'
import {
  normalizeRecoveryPhone,
  validateNewPassword,
  validateRecoveryEmail,
  validateRecoveryPhone,
} from '../validation/recoveryValidation'

const props = defineProps<{ token: string }>()
const router = useRouter()

type Stage = 'checking' | 'form' | 'gone' | 'busy-link' | 'done'
const stage = ref<Stage>('checking')
const submitting = ref(false)

const form = reactive({
  email: '',
  fullName: '',
  password: '',
  businessName: '',
  companyName: '',
  brandAccent: DEFAULT_BRAND_ACCENT as BrandAccentKey,
})
const phoneCountryIso = ref(DEFAULT_PHONE_COUNTRY)
const phoneNational = ref('')
const phone = computed(() =>
  phoneNational.value === '' ? '' : composePhone(phoneCountryIso.value, phoneNational.value),
)

const errors = reactive<{ email?: string; phone?: string; fullName?: string; password?: string }>(
  {},
)
const attempted = ref(false)
const formError = ref('')
const emailTaken = ref(false)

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

function validate() {
  errors.email = validateRecoveryEmail(form.email)
  errors.phone = validateRecoveryPhone(phone.value)
  errors.fullName = form.fullName.trim() ? undefined : 'Escribe tu nombre.'
  errors.password = validateNewPassword(form.password, form.email)
  return !errors.email && !errors.phone && !errors.fullName && !errors.password
}

function onInput() {
  emailTaken.value = false
  if (attempted.value) validate()
}

async function loadLink() {
  stage.value = 'checking'
  const outcome = await checkSignupLink(props.token)
  switch (outcome.kind) {
    case 'valid':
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
  const outcome = await registerWithInvite(props.token, {
    email: form.email,
    phone: normalizeRecoveryPhone(phone.value),
    fullName: form.fullName,
    password: form.password,
    businessName: form.businessName,
    companyName: form.companyName,
    brandAccent: form.brandAccent,
    logo: logoBlob.value,
  })
  submitting.value = false
  switch (outcome.kind) {
    case 'created':
      // Nada de la contraseña queda en memoria de la página.
      form.password = ''
      stage.value = 'done'
      return
    case 'gone':
      stage.value = 'gone'
      return
    case 'email-taken':
      emailTaken.value = true
      errors.email = 'Ya existe una cuenta con ese correo. Usa otro correo o inicia sesión.'
      document.querySelector<HTMLElement>('.signup-form input[name="email"]')?.focus()
      return
    case 'validation-error':
      formError.value = outcome.detail ?? 'Revisa los datos: alguno no tiene un formato válido.'
      return
    case 'rate-limited':
      formError.value = 'Demasiados intentos. Espera unos minutos e inténtalo de nuevo.'
      return
    case 'network-error':
      notifyConnectionLost(() => void onSubmit())
      return
    case 'unexpected-error':
      notifyUnexpectedError(outcome.requestId)
  }
}

onMounted(() => void loadLink())
onBeforeUnmount(clearLogo)

const goToLogin = () => void router.push({ name: 'acceso' })
</script>

<template>
  <AuthSplitLayout class="signup-page" tagline="Tu negocio, listo para recibir reservas.">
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
          Ya puedes entrar con tu correo y tu contraseña. Tu enlace público de reservas se activa en
          <strong>Configuración › Enlace</strong>.
        </p>
      </div>
      <BaseButton variant="primary" size="lg" class="signup-done__login" @click="goToLogin">
        Iniciar sesión
      </BaseButton>
    </div>

    <!-- Formulario -->
    <template v-else>
      <div class="au-head">
        <h1 class="au-title">Crea tu cuenta</h1>
        <p class="au-lead">Registra tu negocio en Nava Agenda. Te toma un par de minutos.</p>
      </div>

      <BaseAlert v-if="formError" variant="danger" title="No pudimos crear tu cuenta">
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

        <fieldset class="signup-optional">
          <legend class="signup-optional__legend">Tu negocio (opcional)</legend>
          <BaseInput
            v-model="form.businessName"
            name="businessName"
            label="Nombre del negocio"
            autocomplete="organization"
            placeholder="Como lo verán tus clientes"
            :maxlength="120"
            :disabled="submitting"
          />
          <BaseInput
            v-model="form.companyName"
            name="companyName"
            label="Empresa"
            placeholder="Razón social, si tienes una"
            hint="Aparte del nombre del negocio."
            :maxlength="80"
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

        <BaseButton
          type="submit"
          variant="primary"
          size="lg"
          :loading="submitting"
          loading-label="Creando tu cuenta…"
          :disabled="submitting"
        >
          {{ submitting ? 'Creando tu cuenta…' : 'Crear cuenta' }}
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
</style>
