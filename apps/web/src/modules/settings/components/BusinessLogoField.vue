<script setup lang="ts">
/**
 * BusinessLogoField · el logo del negocio en Configuración > Marca (DEC-195). Muestra el
 * logo (o el nombre como monograma), deja elegir un archivo o soltarlo sobre el marco, lo
 * reduce en el navegador (shared/model/prepareLogo.ts) y lo envía AL INSTANTE: a diferencia del
 * nombre y el color, no espera a «Guardar cambios» porque subir una imagen es una acción
 * con su propio resultado. Quitarlo también es inmediato.
 *
 * Accesibilidad: todo se opera con botones reales; el estado y los errores se anuncian en
 * una región `aria-live`; el marco es decorativo (el nombre del negocio ya está en el
 * formulario). El giro de «preparando» respeta `prefers-reduced-motion`.
 */
import { computed, onBeforeUnmount, ref, useId } from 'vue'
import { BaseButton } from '@/shared/ui'
import { privateBusinessLogoUrl } from '@/shared/api/businessLogoUrl'
import {
  LOGO_ACCEPT_ATTRIBUTE,
  prepareLogo,
  type PrepareLogoFailure,
} from '@/shared/model/prepareLogo'
import { removeBusinessLogo, uploadBusinessLogo } from '../api/logoApi'

const props = defineProps<{
  /** Versión del logo guardado (`logoUpdatedAt`), null si el negocio no tiene. */
  logoUpdatedAt: string | null
  businessName: string
  disabled?: boolean
}>()
const emit = defineEmits<{ 'update:logoUpdatedAt': [value: string | null] }>()

const fileInputRef = ref<HTMLInputElement | null>(null)
const hintId = `${useId()}-hint`
const busy = ref(false)
const dragging = ref(false)
const status = ref('')
const failed = ref(false)
// Vista previa local mientras llega la respuesta; se libera al terminar.
const previewUrl = ref<string | null>(null)

const failureMessages: Record<PrepareLogoFailure | 'rejected' | 'network' | 'unexpected', string> =
  {
    'unsupported-type': 'Ese archivo no es una imagen PNG, JPG o WebP.',
    'too-large': 'La imagen es demasiado pesada. Prueba con una más liviana (menos de 12 MB).',
    'too-small': 'La imagen es muy pequeña. Elige una de al menos 32 × 32 píxeles.',
    unreadable: 'No pudimos leer esa imagen. Prueba con otra.',
    rejected: 'El servidor no aceptó esa imagen. Usa un PNG o JPG de hasta 512 KiB.',
    network: 'No pudimos conectar. Revisa tu conexión e inténtalo de nuevo.',
    unexpected: 'No pudimos guardar el logo. Inténtalo de nuevo.',
  }

const shownUrl = computed(() => previewUrl.value ?? privateBusinessLogoUrl(props.logoUpdatedAt))
const monogram = computed(() => props.businessName.trim().charAt(0).toUpperCase() || '·')

function fail(reason: keyof typeof failureMessages) {
  failed.value = true
  status.value = failureMessages[reason]
}

function clearPreview() {
  if (previewUrl.value) URL.revokeObjectURL(previewUrl.value)
  previewUrl.value = null
}

async function useFile(file: File) {
  if (props.disabled || busy.value) return
  failed.value = false
  status.value = 'Preparando el logo…'
  busy.value = true
  try {
    const prepared = await prepareLogo(file)
    if (prepared.kind === 'error') return fail(prepared.reason)
    previewUrl.value = prepared.previewUrl
    const outcome = await uploadBusinessLogo(prepared.blob)
    if (outcome.kind === 'success') {
      emit('update:logoUpdatedAt', outcome.logoUpdatedAt)
      status.value = 'Logo guardado. Ya se ve en tu reserva, en «Mi turno» y en los correos.'
    } else {
      fail(
        outcome.kind === 'validation-error'
          ? 'rejected'
          : outcome.kind === 'network-error'
            ? 'network'
            : 'unexpected',
      )
    }
  } finally {
    clearPreview()
    busy.value = false
  }
}

async function remove() {
  if (props.disabled || busy.value) return
  failed.value = false
  busy.value = true
  status.value = 'Quitando el logo…'
  try {
    const outcome = await removeBusinessLogo()
    if (outcome.kind === 'success') {
      emit('update:logoUpdatedAt', null)
      status.value = 'Logo quitado. Se mostrará el nombre del negocio.'
    } else {
      fail(outcome.kind === 'network-error' ? 'network' : 'unexpected')
    }
  } finally {
    busy.value = false
  }
}

function onPick(event: Event) {
  const input = event.target as HTMLInputElement
  const file = input.files?.[0]
  input.value = ''
  if (file) void useFile(file)
}

function onDrop(event: DragEvent) {
  dragging.value = false
  const file = event.dataTransfer?.files?.[0]
  if (file) void useFile(file)
}

onBeforeUnmount(clearPreview)
</script>

<template>
  <div class="logo-field">
    <span class="logo-field__label">Logo del negocio</span>
    <div class="logo-field__row">
      <div
        class="logo-field__frame"
        :class="{ 'logo-field__frame--dragging': dragging, 'logo-field__frame--busy': busy }"
        data-testid="logo-frame"
        @dragover.prevent="dragging = true"
        @dragleave="dragging = false"
        @drop.prevent="onDrop"
      >
        <img v-if="shownUrl" :src="shownUrl" alt="" class="logo-field__image" />
        <span v-else class="logo-field__monogram" aria-hidden="true">{{ monogram }}</span>
      </div>
      <div class="logo-field__actions">
        <BaseButton
          type="button"
          variant="secondary"
          :disabled="disabled || busy"
          :aria-describedby="hintId"
          @click="fileInputRef?.click()"
        >
          {{ shownUrl ? 'Cambiar logo' : 'Elegir logo' }}
        </BaseButton>
        <BaseButton
          v-if="shownUrl && !previewUrl"
          type="button"
          variant="ghost"
          :disabled="disabled || busy"
          @click="remove"
        >
          Quitar logo
        </BaseButton>
        <input
          ref="fileInputRef"
          type="file"
          class="logo-field__input"
          :accept="LOGO_ACCEPT_ATTRIBUTE"
          tabindex="-1"
          aria-hidden="true"
          data-testid="logo-input"
          @change="onPick"
        />
      </div>
    </div>
    <p :id="hintId" class="logo-field__hint">
      Es lo primero que ve tu cliente. Se guarda al elegirlo. PNG, JPG o WebP; se reduce solo y
      conserva la transparencia.
    </p>
    <p
      class="logo-field__status"
      :class="{ 'logo-field__status--error': failed }"
      role="status"
      aria-live="polite"
    >
      {{ status }}
    </p>
  </div>
</template>

<style scoped>
.logo-field {
  display: grid;
  gap: var(--space-2);
}
.logo-field__label {
  font-size: var(--font-size-body-sm);
  font-weight: 600;
  color: var(--color-text);
}
.logo-field__row {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--space-4);
}
.logo-field__frame {
  display: grid;
  width: 160px;
  height: 88px;
  place-items: center;
  overflow: hidden;
  background: var(--color-surface-sunken, var(--color-surface));
  border: 1px dashed var(--color-border-strong, var(--color-border-subtle));
  border-radius: var(--radius-md);
  transition: border-color var(--motion-duration-fast) var(--motion-easing-standard);
}
.logo-field__frame--dragging {
  border-color: var(--color-action);
  border-style: solid;
}
.logo-field__frame--busy {
  opacity: 0.6;
}
.logo-field__image {
  max-width: 100%;
  max-height: 100%;
  object-fit: contain;
}
.logo-field__monogram {
  font-family: var(--font-family-display, serif);
  font-size: 40px;
  color: var(--color-text-secondary);
}
.logo-field__actions {
  display: flex;
  flex-wrap: wrap;
  gap: var(--space-2);
}
.logo-field__input {
  display: none;
}
.logo-field__hint,
.logo-field__status {
  margin: 0;
  font-size: var(--font-size-body-sm);
  color: var(--color-text-secondary);
}
.logo-field__status--error {
  color: var(--color-danger-text, var(--color-text));
}
.logo-field__status:empty {
  display: none;
}
@media (prefers-reduced-motion: reduce) {
  .logo-field__frame {
    transition: none;
  }
}
</style>
