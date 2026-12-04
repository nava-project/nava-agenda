<script setup lang="ts">
/**
 * BusinessBrand · el negocio como protagonista de la cabecera (DEC-195): su logo grande y,
 * junto a él, su nombre. Sin logo —o si la imagen no carga— muestra solo el nombre en la
 * tipografía de títulos, así la cabecera nunca queda rota ni vacía. Nava Agenda queda como
 * firma discreta aparte (PoweredByNava).
 *
 * Accesibilidad: el logo lleva el nombre del negocio como texto alternativo; cuando el nombre
 * ya está escrito al lado (`showName`) la imagen es decorativa para no leerlo dos veces.
 */
import { computed, ref, watch } from 'vue'

interface Props {
  name: string
  /** URL del logo, null si el negocio no tiene. */
  logoUrl: string | null
  /** md: cabeceras del panel y de las pantallas del cliente. lg: portada de la reserva. */
  size?: 'md' | 'lg'
  /** Escribe el nombre junto al logo. Siempre se escribe si no hay logo. */
  showName?: boolean
  /** Color del texto: hereda el de la cabecera por defecto. */
  inverted?: boolean
}
const props = withDefaults(defineProps<Props>(), { size: 'md', showName: true, inverted: false })

// Una imagen que falla (404 tras quitarla desde otra pestaña, red) cae al nombre.
const failed = ref(false)
watch(
  () => props.logoUrl,
  () => (failed.value = false),
)
const showImage = computed(() => !!props.logoUrl && !failed.value)
const nameVisible = computed(() => props.showName || !showImage.value)
</script>

<template>
  <span
    class="business-brand"
    :class="[`business-brand--${size}`, { 'business-brand--inverted': inverted }]"
  >
    <img
      v-if="showImage"
      class="business-brand__logo"
      :src="logoUrl ?? undefined"
      :alt="nameVisible ? '' : name"
      data-testid="business-logo"
      @error="failed = true"
    />
    <span v-if="nameVisible" class="business-brand__name" data-testid="business-name">{{
      name
    }}</span>
  </span>
</template>

<style scoped>
.business-brand {
  display: inline-flex;
  min-width: 0;
  align-items: center;
  gap: var(--space-3);
  color: inherit;
}
.business-brand__logo {
  display: block;
  width: auto;
  max-width: 220px;
  object-fit: contain;
}
.business-brand--md .business-brand__logo {
  height: 44px;
}
.business-brand--lg .business-brand__logo {
  height: var(--business-brand-logo-height, 72px);
  max-width: min(320px, 70vw);
}
.business-brand__name {
  min-width: 0;
  overflow: hidden;
  font-family: var(--font-family-display, var(--font-family-base));
  line-height: 1.1;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.business-brand--md .business-brand__name {
  font-size: var(--business-brand-name-size, 26px);
}
.business-brand--lg .business-brand__name {
  font-size: clamp(32px, 6vw, 44px);
}
@media (max-width: 480px) {
  .business-brand--md .business-brand__logo {
    height: 36px;
    max-width: 150px;
  }
  .business-brand--md .business-brand__name {
    font-size: min(var(--business-brand-name-size, 26px), 22px);
  }
}
</style>
