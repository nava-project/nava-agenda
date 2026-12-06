<script setup lang="ts">
// Segundo paso del registro por invitación (issue #893, DEC-201): escribir el código de 6
// dígitos que llegó al correo o al WhatsApp elegido. Es presentacional: la página es dueña del
// formulario (así «Cambiar correo» vuelve sin perder nada), del temporizador y de las llamadas.
// El reenvío muestra la cuenta regresiva con el mismo atardecer que la recuperación de acceso.
import { computed } from 'vue'
import { BaseButton, OtpInput, ResendDusk } from '@/shared/ui'
import type { SignupChannel } from '../api/signupApi'

const props = defineProps<{
  channel: SignupChannel
  /** El correo o el teléfono al que se envió, tal como lo escribió la persona. */
  destination: string
  /** Los 6 dígitos (v-model). */
  code: string
  /** Texto de error bajo las casillas (código incorrecto, vencido o agotado). */
  error?: string
  /** Aviso neutro bajo las casillas («Te enviamos otro código»). */
  note?: string
  /** Se está verificando y creando la cuenta. */
  verifying?: boolean
  /** Se está pidiendo otro código. */
  resending?: boolean
  /** Segundos que faltan para poder pedir otro código; 0 = ya se puede. */
  resendRemaining: number
  /** Segundos de espera completos de este código (para el atardecer). */
  resendTotal: number
  /** Cambia en cada envío para que el atardecer vuelva a empezar. */
  cooldownRound: number
}>()

const emit = defineEmits<{
  'update:code': [value: string]
  submit: []
  resend: []
  'change-contact': []
}>()

const canResend = computed(() => props.resendRemaining <= 0 && !props.resending)
const busy = computed(() => !!props.verifying || !!props.resending)
const channelLabel = computed(() => (props.channel === 'whatsapp' ? 'WhatsApp' : 'correo'))
const changeLabel = computed(() =>
  props.channel === 'whatsapp' ? 'Cambiar el número' : 'Cambiar el correo',
)
</script>

<template>
  <form class="code-step" novalidate @submit.prevent="emit('submit')">
    <p class="code-step__sent" role="status">
      Te enviamos un código de 6 dígitos por {{ channelLabel }} a
      <strong class="code-step__destination">{{ destination }}</strong
      >. Vale 10 minutos.
    </p>

    <OtpInput
      :model-value="code"
      label="Código de 6 dígitos"
      name="code"
      reserve-message
      :disabled="busy"
      :error="error"
      :note="note"
      @update:model-value="emit('update:code', $event)"
    />

    <div class="code-step__actions">
      <BaseButton
        type="submit"
        variant="primary"
        size="lg"
        :loading="verifying"
        loading-label="Creando tu cuenta…"
        :disabled="busy"
      >
        {{ verifying ? 'Creando tu cuenta…' : 'Verificar y crear cuenta' }}
      </BaseButton>

      <BaseButton
        type="button"
        variant="secondary"
        size="md"
        class="code-step__resend"
        :disabled="!canResend || verifying"
        @click="emit('resend')"
      >
        <ResendDusk
          v-if="resendRemaining > 0"
          :key="cooldownRound"
          :total="resendTotal"
          :remaining="resendRemaining"
        />
        {{ resendRemaining > 0 ? `Reenviar en ${resendRemaining} s` : 'Reenviar código' }}
      </BaseButton>
    </div>

    <p class="code-step__back">
      <button type="button" class="au-link" :disabled="busy" @click="emit('change-contact')">
        {{ changeLabel }}
      </button>
    </p>
  </form>
</template>

<style scoped>
.code-step {
  display: flex;
  flex-direction: column;
  gap: var(--space-5);
  width: 100%;
}

.code-step__sent {
  margin: 0;
  font-size: 16px;
  line-height: 24px;
  color: var(--color-text-secondary);
}

.code-step__destination {
  overflow-wrap: anywhere;
  color: var(--color-text-primary);
}

.code-step__actions {
  display: flex;
  flex-direction: column;
  gap: var(--space-3);
}

.code-step__back {
  margin: 0;
}

.code-step__back .au-link {
  min-height: 44px;
  padding: 0;
  font: inherit;
  font-size: 15px;
  font-weight: 600;
  cursor: pointer;
  background: none;
  border: 0;
}
</style>
