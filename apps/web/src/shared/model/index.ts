// Modelos y utilidades de dominio compartidas de verdad entre módulos, según
// nava-docs/agenda/03-desarrollo/estandar-frontend-vue.md. Cada pieza se importa por su
// archivo; este índice reúne solo la marca y las preferencias de pantalla
// (DEC-110), que todo el panel privado consume.
export {
  appearance,
  DEFAULT_APPEARANCE,
  isDefaultAppearance,
  MOTION_MODES,
  resetAppearance,
  setMotion,
  setTextScale,
  setTheme,
  TEXT_SCALES,
  TEXT_SCALE_KEYS,
  THEME_MODES,
} from './appearanceStore'
export type { AppearancePrefs, MotionMode, TextScaleKey, ThemeMode } from './appearanceStore'
export {
  accentByKey,
  BRAND_ACCENTS,
  contrastRatio,
  DEFAULT_BRAND_ACCENT,
  isBrandAccentKey,
  SURFACE_INK,
  SURFACE_IVORY,
} from './brandPalette'
export type { BrandAccent, BrandAccentKey } from './brandPalette'
export { deriveAccentFamily, paintBusinessAccent } from './brandDerived'
export {
  brandState,
  effectiveAccent,
  isEmployeeProfile,
  isSoloProfile,
  panelProfile,
  resetBrand,
  setAccentPreview,
  setBrand,
  vocabulary,
  worksOwnProfessional,
} from './brandStore'
export {
  buildVocabulary,
  buildVocabularyFromTerms,
  capitalize,
  DEFAULT_BRAND,
  isPanelProfile,
  normalizeTerm,
  PANEL_PROFILES,
  TERM_MAX_LENGTH,
  TERM_MIN_LENGTH,
  validateTerm,
} from './vocabulary'
export type { BrandSettings, Gender, PanelProfile, Vocabulary, VocabularyTerms } from './vocabulary'
export {
  attachWorkspaceTheme,
  effectiveZoom,
  MIN_EFFECTIVE_WIDTH,
  resolvedTheme,
} from './workspaceTheme'
