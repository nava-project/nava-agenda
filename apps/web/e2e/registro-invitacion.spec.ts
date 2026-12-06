import { test, expect, type Page } from '@playwright/test'
import { randomBytes } from 'node:crypto'
import { readFileSync } from 'node:fs'

/**
 * Recorrido E2E del registro por invitación contra el API real y PostgreSQL real: formulario,
 * código de verificación y cuenta creada (issue #899; DEC-199, DEC-201 y DEC-202). Cada enlace se
 * crea con el comando interno y se pasa por entorno:
 *
 *   E2E_SIGNUP_TOKEN              enlace vigente de una cuenta de empresa (se consume)
 *   E2E_SIGNUP_INDEPENDENT_TOKEN  enlace vigente de una cuenta independiente (se consume)
 *   E2E_SIGNUP_GONE_TOKEN         enlace ya usado o vencido
 *   E2E_SIGNUP_CODE_FILE          archivo donde el API local deja el código enviado
 *                                 (APP_SIGNUP_CODE_CAPTURE_FILE; solo local/test)
 *
 * Sin la variable, la prueba correspondiente se omite: no hay forma de fabricar un enlace ni de
 * leer el código desde el navegador. El correo es nuevo en cada corrida (la base persiste).
 *
 * El archivo guarda solo el último código y cada enlace se gasta una vez: se corre un proyecto de
 * Playwright a la vez (`--project=chromium-desktop`) y las pruebas van en serie.
 */
const COMPANY_TOKEN = process.env.E2E_SIGNUP_TOKEN
const INDEPENDENT_TOKEN = process.env.E2E_SIGNUP_INDEPENDENT_TOKEN
const GONE_TOKEN = process.env.E2E_SIGNUP_GONE_TOKEN
const CODE_FILE = process.env.E2E_SIGNUP_CODE_FILE

/**
 * El API deja en el archivo solo el último código enviado y los proyectos de Playwright corren en
 * paralelo: se espera el que va dirigido al correo de esta cuenta para no usar el de otra.
 */
async function sentCode(destination: string): Promise<string> {
  if (!CODE_FILE) throw new Error('Falta E2E_SIGNUP_CODE_FILE')
  const file = CODE_FILE
  let code = ''
  await expect
    .poll(
      () => {
        try {
          const sent = JSON.parse(readFileSync(file, 'utf8')) as {
            destination: string
            code: string
          }
          code = sent.destination === destination ? sent.code : ''
        } catch {
          code = ''
        }
        return code
      },
      { message: 'el código enviado a esta cuenta', timeout: 10_000 },
    )
    .not.toBe('')
  return code
}

interface Account {
  token: string
  email: string
  password: string
  businessName: string
  /** Etiqueta del nombre del negocio, que cambia según el tipo de cuenta. */
  businessLabel: string
}

/** Llena el paso 1 (sin el lugar de atención) y pide el código. */
async function fillAndSendCode(page: Page, account: Account) {
  await page.goto(`/registro/${account.token}`)
  await expect(page.getByRole('heading', { name: 'Crea tu cuenta' })).toBeVisible()
  await page.getByLabel('Correo', { exact: true }).fill(account.email)
  await page.locator('input[name="phone"]').fill('3001112233')
  await page.getByLabel('Tu nombre').fill('Dueña de prueba')
  await page.locator('input[name="password"]').fill(account.password)
  await page.locator('input[name="passwordConfirmation"]').fill(account.password)
  await page.getByLabel(account.businessLabel).fill(account.businessName)
  await page.locator('input[name="brandAccent"][value="emerald"]').check()
}

/** Escribe el código, lo verifica y comprueba que no hay sesión hasta iniciarla a mano. */
async function verifyAndLogin(page: Page, account: Account) {
  await page.getByRole('button', { name: 'Enviar código' }).click()
  await expect(page.getByRole('heading', { name: /Confirma tu/ })).toBeVisible()

  // Un código equivocado se corrige sin perder el formulario.
  const real = await sentCode(account.email)
  const wrong = real === '111111' ? '222222' : '111111'
  const codeInput = page.locator('.code-step input').first()
  await codeInput.click()
  await page.keyboard.type(wrong)
  await page.getByRole('button', { name: 'Verificar y crear cuenta' }).click()
  await expect(page.getByText('El código no es correcto')).toBeVisible()

  await codeInput.click()
  await page.keyboard.type(real)
  await page.getByRole('button', { name: 'Verificar y crear cuenta' }).click()
  await expect(page.getByRole('heading', { name: 'Tu cuenta está lista' })).toBeVisible()
  await expect(page.getByText('Configuración › Enlace')).toBeVisible()

  // No hay sesión: una ruta privada sigue llevando al acceso.
  await page.goto('/panel')
  await expect(page).toHaveURL(/\/acceso/)
  await page.getByLabel('Correo', { exact: true }).fill(account.email)
  await page.getByLabel('Contraseña', { exact: true }).fill(account.password)
  await page.getByRole('button', { name: 'Iniciar sesión' }).click()
  await expect(page).toHaveURL(/\/panel/)
  await expect(page.getByText(account.businessName)).toBeVisible()

  // El enlace quedó usado: el mismo mensaje que uno vencido.
  await page.context().clearCookies()
  await page.goto(`/registro/${account.token}`)
  await expect(
    page.getByRole('heading', { name: 'Este enlace ya no está disponible' }),
  ).toBeVisible()
}

function newAccount(token: string, businessLabel: string): Account {
  const suffix = randomBytes(4).toString('hex')
  return {
    token,
    email: `dueno.${suffix}@example.test`,
    password: `Zq7!${suffix}-tR9#vL2`,
    businessName: `Negocio ${suffix}`,
    businessLabel,
  }
}

test.describe('Registro por invitación (#889, #894, #898)', () => {
  test.describe.configure({ mode: 'serial' })

  test('cuenta de empresa: código de verificación y acceso con la cuenta creada', async ({
    page,
  }) => {
    test.skip(!COMPANY_TOKEN || !CODE_FILE, 'Falta E2E_SIGNUP_TOKEN o E2E_SIGNUP_CODE_FILE')
    const account = newAccount(COMPANY_TOKEN as string, 'Nombre del negocio')
    await fillAndSendCode(page, account)
    // La empresa no pregunta por el lugar de atención (DEC-202).
    await expect(page.getByText('Dónde atiendes')).toHaveCount(0)
    await verifyAndLogin(page, account)
  })

  test('cuenta independiente: responde que no tiene lugar de atención', async ({ page }) => {
    test.skip(
      !INDEPENDENT_TOKEN || !CODE_FILE,
      'Falta E2E_SIGNUP_INDEPENDENT_TOKEN o E2E_SIGNUP_CODE_FILE',
    )
    const account = newAccount(INDEPENDENT_TOKEN as string, 'Nombre con el que te encuentran')
    await fillAndSendCode(page, account)

    // La pregunta es obligatoria y no viene preseleccionada.
    await expect(
      page.getByText('¿Tienes un lugar donde atiendes que quieras mostrar?'),
    ).toBeVisible()
    await page.getByRole('button', { name: 'Enviar código' }).click()
    await expect(page.getByRole('heading', { name: /Confirma tu/ })).toHaveCount(0)
    await page.locator('label:has(input[name="hasPlace"][value="no"])').click()
    await verifyAndLogin(page, account)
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
