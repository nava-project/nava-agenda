// Barra de seguridad de la contraseña del registro (issue #893, DEC-201). Es ORIENTACIÓN, no
// regla: la política vigente es la de DEC-063 (10 a 128 caracteres, sin exigir mayúsculas,
// números ni símbolos, distinta del correo) y solo el servidor la hace cumplir. La heurística es
// propia y sin dependencias (zxcvbn pesa cerca de 800 KB con sus diccionarios, mucho para una
// pantalla que se usa una vez): premia la longitud y la variedad de caracteres, y castiga lo
// que cualquiera probaría primero (claves muy comunes, repeticiones, secuencias, el correo).
import { NEW_PASSWORD_MIN_LENGTH } from '../validation/recoveryValidation'

export type PasswordStrengthLevel = 0 | 1 | 2 | 3 | 4

export interface PasswordStrength {
  /** 0 = vacía; 1 débil, 2 aceptable, 3 buena, 4 fuerte. */
  level: PasswordStrengthLevel
  /** «Débil», «Aceptable», «Buena» o «Fuerte»; vacío si no hay contraseña. */
  label: string
  /** Una pista concreta para mejorarla, o vacío si ya es fuerte. */
  tip: string
}

const LABELS = ['', 'Débil', 'Aceptable', 'Buena', 'Fuerte'] as const

// Claves que aparecen en todas las listas de filtradas. Corta a propósito: la intención es
// avisar de lo evidente, no sustituir una lista de contraseñas filtradas (DEC-063 la descartó).
const COMMON = [
  '1234567890',
  '0123456789',
  '12345678910',
  'qwertyuiop',
  'asdfghjkl',
  'zxcvbnm',
  'password',
  'contrasena',
  'contraseña',
  'iloveyou',
  'abcdefghij',
  'letmein',
  'admin',
  'welcome',
  'bienvenido',
  'colombia',
  'medellin',
  'bogota',
  'nava',
  'agenda',
]

function normalizeForCompare(value: string): string {
  return value.toLowerCase().normalize('NFD').replace(/[̀-ͯ]/g, '')
}

/** ¿Es una repetición de un trozo corto («abcabcabcabc», «aaaaaaaaaa»)? */
function isRepetition(value: string): boolean {
  for (let size = 1; size <= Math.floor(value.length / 2); size += 1) {
    if (value.length % size !== 0) continue
    if (value.slice(0, size).repeat(value.length / size) === value) return true
  }
  return false
}

/** ¿Es una secuencia consecutiva («123456789012», «abcdefghijkl»), ascendente o descendente? */
function isSequence(value: string): boolean {
  if (value.length < 6) return false
  let step = 0
  for (let i = 1; i < value.length; i += 1) {
    let diff = value.charCodeAt(i) - value.charCodeAt(i - 1)
    // Los dígitos dan la vuelta: «…890123» sigue siendo una secuencia.
    if (/[0-9]/.test(value[i]!) && /[0-9]/.test(value[i - 1]!)) {
      if (diff === -9) diff = 1
      else if (diff === 9) diff = -1
    }
    if (Math.abs(diff) !== 1) return false
    if (step === 0) step = diff
    else if (diff !== step) return false
  }
  return true
}

function characterClasses(value: string): number {
  let classes = 0
  if (/[a-zß-ÿ]/.test(value)) classes += 1
  if (/[A-ZÀ-Þ]/.test(value)) classes += 1
  if (/[0-9]/.test(value)) classes += 1
  if (/[^A-Za-z0-9À-ÿ]/.test(value)) classes += 1
  return classes
}

/**
 * Evalúa la contraseña. `email` (opcional) se usa para castigar la que lo repite o lo contiene.
 * Es una función pura: misma entrada, misma salida, sin tocar la red ni guardar nada.
 */
export function evaluatePasswordStrength(password: string, email = ''): PasswordStrength {
  if (password === '') return { level: 0, label: '', tip: '' }

  const flat = normalizeForCompare(password)
  const mail = normalizeForCompare(email.trim())
  const local = mail.split('@')[0] ?? ''
  const unique = new Set(password).size
  const classes = characterClasses(password)

  const tooShort = password.length < NEW_PASSWORD_MIN_LENGTH
  const isMail = mail !== '' && flat === mail
  const containsLocalPart = local.length >= 4 && flat.includes(local)
  const isCommon = COMMON.some((word) => flat === word)
  const containsCommon = COMMON.some((word) => word.length >= 5 && flat.includes(word))
  const lowVariety = unique <= 3 || isRepetition(flat) || isSequence(flat)

  // Débil: no cumple DEC-063 o es lo primero que probaría cualquiera.
  if (tooShort || isMail || isCommon || lowVariety) {
    const tip = tooShort
      ? `Usa al menos ${NEW_PASSWORD_MIN_LENGTH} caracteres.`
      : isMail
        ? 'No uses tu correo como contraseña.'
        : 'Evita claves comunes, repeticiones y secuencias.'
    return { level: 1, label: LABELS[1], tip }
  }

  // Aceptable es el piso de lo que el servidor admite; lo común dentro de una clave más larga o
  // el nombre del correo lo mantienen ahí por más larga que sea.
  if (containsCommon || containsLocalPart) {
    return {
      level: 2,
      label: LABELS[2],
      tip: containsLocalPart
        ? 'No uses partes de tu correo.'
        : 'Evita palabras comunes; mejor una frase tuya.',
    }
  }

  const strong = password.length >= 16 && unique >= 10
  if (strong) return { level: 4, label: LABELS[4], tip: '' }

  const good = (password.length >= 12 && unique >= 8) || (classes >= 3 && unique >= 8)
  if (good) {
    return { level: 3, label: LABELS[3], tip: 'Con 16 caracteres o más sería fuerte.' }
  }
  return {
    level: 2,
    label: LABELS[2],
    tip: 'Más larga o con más variedad de caracteres mejora la clave.',
  }
}
