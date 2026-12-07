<script setup lang="ts">
/**
 * PoweredByNava · la firma pequeña y discreta de la plataforma (DEC-195): «Potenciado por»
 * con el logo de Nava Agenda. Reemplaza al wordmark como protagonista: el protagonista es el
 * negocio. Es texto con un logo decorativo; no es un enlace ni compite con la acción de la
 * pantalla.
 */
import AgendaLogo from './AgendaLogo.vue'

withDefaults(defineProps<{ inverted?: boolean }>(), { inverted: false })
</script>

<template>
  <span
    class="powered-by"
    :class="{ 'powered-by--inverted': inverted }"
    data-testid="powered-by-nava"
  >
    <span class="powered-by__lead">Potenciado por</span>
    <AgendaLogo class="powered-by__logo" />
    <span class="powered-by__name">Nava Agenda</span>
  </span>
</template>

<style scoped>
.powered-by {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  font-size: 12px;
  line-height: 1;
  /* Discreta por tamaño y color, nunca por opacidad: la bajaba del contraste mínimo (#906). */
  color: var(--color-text-secondary);
  white-space: nowrap;
}
.powered-by--inverted {
  color: var(--color-on-strong-muted);
}
.powered-by__logo {
  width: 16px;
  height: 16px;
  flex-shrink: 0;
}
.powered-by__name {
  font-weight: 600;
}
</style>
