<script setup lang="ts">
// Barra de seguridad de la contraseña (issue #893, DEC-201): cuatro tramos y una palabra. El
// color nunca va solo: el nivel también se lee («Seguridad: Buena») y cambia de forma (cuántos
// tramos se llenan). Es orientación; solo el mínimo de DEC-063 bloquea el envío.
import { computed } from 'vue'
import { evaluatePasswordStrength } from '../model/passwordStrength'

const props = defineProps<{ password: string; email?: string }>()

const strength = computed(() => evaluatePasswordStrength(props.password, props.email ?? ''))
</script>

<template>
  <div class="strength" :data-level="strength.level">
    <div class="strength__bar" aria-hidden="true">
      <span
        v-for="segment in 4"
        :key="segment"
        class="strength__segment"
        :class="{ 'strength__segment--on': segment <= strength.level }"
      />
    </div>
    <!-- Región viva: el lector oye el nivel al cambiar, sin repetirlo en cada pulsación igual. -->
    <p class="strength__text" role="status" aria-live="polite">
      <template v-if="strength.level > 0">
        <span class="strength__label">Seguridad: {{ strength.label }}</span>
        <span v-if="strength.tip" class="strength__tip"> · {{ strength.tip }}</span>
      </template>
      <template v-else>Escribe tu contraseña para ver qué tan segura es.</template>
    </p>
  </div>
</template>

<style scoped>
.strength {
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
  margin-top: calc(var(--space-2) * -1);
}

.strength__bar {
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
  gap: 6px;
}

.strength__segment {
  height: 6px;
  background: var(--color-border-subtle, rgb(128 128 128 / 30%));
  border-radius: 3px;
  transition: background-color 160ms var(--au-ease, ease);
}

.strength[data-level='1'] .strength__segment--on {
  background: var(--color-danger-action, #b3261e);
}

.strength[data-level='2'] .strength__segment--on {
  background: var(--color-warning-border, #b7791f);
}

.strength[data-level='3'] .strength__segment--on {
  background: var(--color-brass-body, #8a6a1f);
}

.strength[data-level='4'] .strength__segment--on {
  background: var(--color-success-border, #2f7d4f);
}

.strength__text {
  min-height: 20px;
  margin: 0;
  font-size: 13px;
  line-height: 20px;
  color: var(--color-text-secondary);
}

.strength__label {
  font-weight: 600;
  color: var(--color-text-primary);
}

@media (prefers-reduced-motion: reduce) {
  .strength__segment {
    transition: none;
  }
}
</style>
