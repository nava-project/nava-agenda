import { test, expect } from '@playwright/test'
import { randomBytes } from 'node:crypto'

/**
 * Recorrido E2E del registro por invitación (issue #889, DEC-199) contra el API real y
 * PostgreSQL real. Cada enlace se crea con el comando interno y se pasa por entorno:
 *
 *   E2E_SIGNUP_TOKEN          enlace vigente (se consume en la prueba de éxito)
 *   E2E_SIGNUP_GONE_TOKEN     enlace ya usado o vencido
 *
 * Sin la variable, la prueba correspondiente se omite: no hay forma de fabricar un enlace
 * desde el navegador. El correo es nuevo en cada corrida (la base persiste).
 */
const TOKEN = process.env.E2E_SIGNUP_TOKEN
const GONE_TOKEN = process.env.E2E_SIGNUP_GONE_TOKEN

test.describe('Registro por invitación (#889)', () => {
  test('crea la cuenta, no inicia sesión sola y permite entrar con ella', async ({ page }) => {
    test.skip(!TOKEN, 'Falta E2E_SIGNUP_TOKEN')
    const suffix = randomBytes(4).toString('hex')
    const email = `dueno.${suffix}@example.test`
    const password = `clave-${suffix}-larga`

    await page.goto(`/registro/${TOKEN}`)
    await expect(page.getByRole('heading', { name: 'Crea tu cuenta' })).toBeVisible()
    await page.getByLabel('Correo', { exact: true }).fill(email)
    await page.locator('input[name="phone"]').fill('3001112233')
    await page.getByLabel('Tu nombre').fill('Dueña de prueba')
    await page.locator('input[name="password"]').fill(password)
    await page.getByLabel('Nombre del negocio').fill(`Negocio ${suffix}`)
    await page.locator('input[name="brandAccent"][value="emerald"]').check()
    await page.getByRole('button', { name: 'Crear cuenta' }).click()

    await expect(page.getByRole('heading', { name: 'Tu cuenta está lista' })).toBeVisible()
    await expect(page.getByText('Configuración › Enlace')).toBeVisible()
    // No hay sesión: una ruta privada sigue llevando al acceso.
    await page.goto('/panel')
    await expect(page).toHaveURL(/\/acceso/)

    await page.getByLabel('Correo', { exact: true }).fill(email)
    await page.getByLabel('Contraseña', { exact: true }).fill(password)
    await page.getByRole('button', { name: 'Iniciar sesión' }).click()
    await expect(page).toHaveURL(/\/panel/)
    await expect(page.getByText(`Negocio ${suffix}`)).toBeVisible()

    // El enlace quedó usado: el mismo mensaje que uno vencido.
    await page.context().clearCookies()
    await page.goto(`/registro/${TOKEN}`)
    await expect(
      page.getByRole('heading', { name: 'Este enlace ya no está disponible' }),
    ).toBeVisible()
  })

  test('un enlace usado, vencido o inexistente muestra un único aviso', async ({ page }) => {
    for (const token of [GONE_TOKEN, 'x'.repeat(43)].filter((t): t is string => Boolean(t))) {
      await page.goto(`/registro/${token}`)
      await expect(
        page.getByRole('heading', { name: 'Este enlace ya no está disponible' }),
      ).toBeVisible()
      await expect(page.locator('form')).toHaveCount(0)
    }
  })
})
