import { expect, type FrameLocator, type Page, test } from "@playwright/test";
import { expectFits, openCustomerScreen, openMerchantScreen, openTeamScreen, pay } from "./sale";

// SALE de desarrollo guarda todo entre corridas: cada prueba usa números nuevos.
let counter = 0;
const fresh = (prefix: string) => `${prefix}${String(Date.now()).slice(-7)}${++counter}`;
const pesosIn = (text: string) => Number(text.replace(/[$,]/g, ""));

/** Deja la tarifa sin tolerancia: así un boleto recién entrado ya debe la primera hora. */
async function setTariff(page: Page) {
  const settings = await openMerchantScreen(page, "estacionamiento");
  await settings.getByLabel("Primera hora, en pesos").fill("30");
  await settings.getByLabel("Minutos de cada fracción").fill("15");
  await settings.getByLabel("Precio de cada fracción, en pesos").fill("8");
  await settings.getByLabel("Minutos de tolerancia").fill("0");
  await settings.getByLabel("Máximo por día, en pesos").fill("250");
  await settings.getByLabel("Boleto perdido, en pesos").fill("200");
  await settings.getByLabel("Minutos para salir después de pagar").fill("15");
  await settings.getByRole("button", { name: "Guardar tarifa" }).click();
  await expect(settings.getByText("Tarifa guardada.")).toBeVisible();
  return settings;
}

async function codiToday(settings: FrameLocator) {
  return pesosIn(await settings.locator("#codi").innerText());
}

async function enter(page: Page, number: string) {
  const booth = await openTeamScreen(page, "estacionamiento");
  await booth.getByLabel("Número del boleto que entra").fill(number);
  await booth.getByRole("button", { name: "Registrar entrada" }).click();
  await expect(booth.getByText(`Boleto ${number} entró a las`)).toBeVisible();
  return booth;
}

test("el conductor paga su boleto desde su celular y la caseta lo deja salir", async ({
  page,
  browser,
}) => {
  const settings = await setTariff(page);
  const before = await codiToday(settings);
  const number = fresh("B");
  await enter(page, number);

  const driver = await (await browser.newContext()).newPage();
  const screen = await openCustomerScreen(driver, "estacionamiento");
  await expect(screen.getByText("Primera hora: $30.00")).toBeVisible();
  await expect(screen.getByText("Boleto perdido: $200.00 más el tiempo")).toBeVisible();
  await screen.getByLabel("Número de tu boleto").fill(number.toLowerCase());
  await screen.getByRole("button", { name: "Ver cuánto debo" }).click();
  await expect(screen.getByText(`Boleto ${number}: entraste a las`)).toBeVisible();
  await screen.getByRole("button", { name: "Pagar $30.00" }).click();
  await expect(driver.getByText(`Boleto ${number} · 0 min`)).toBeVisible();
  await pay(driver);

  const booth = await openTeamScreen(page, "estacionamiento");
  await booth.getByText("Salida", { exact: true }).click();
  await booth.getByLabel("Número del boleto que sale").fill(number);
  await expect(async () => {
    await booth.getByRole("button", { name: "Buscar" }).click();
    await expect(booth.getByText("Puede salir")).toBeVisible({ timeout: 1_000 });
  }).toPass({ timeout: 15_000 });
  await booth.getByRole("button", { name: "Registrar salida" }).click();
  await expect(booth.getByText(`Salida del boleto ${number} registrada.`)).toBeVisible();

  const owner = await openMerchantScreen(page, "estacionamiento");
  await expect.poll(() => codiToday(owner)).toBe(before + 30);
});

test("la caseta no deja salir al que debe y le cobra ahí mismo", async ({ page }) => {
  await setTariff(page);
  const number = fresh("C");
  const booth = await enter(page, number);
  await booth.getByText("Salida", { exact: true }).click();
  await booth.getByLabel("Número del boleto que sale").fill(number);
  await booth.getByRole("button", { name: "Buscar" }).click();
  await expect(booth.getByText("Debe $30.00")).toBeVisible();
  await expect(booth.getByRole("button", { name: "Registrar salida" })).toBeHidden();
  await booth.getByRole("button", { name: "Cobrar $30.00" }).click();
  await expect(page).toHaveURL(/\/comercio\/cobrar\/[0-9a-f-]{36}/);
  await expect(page.getByText("$30.00", { exact: true })).toBeVisible();
});

test("la caseta cobra el boleto perdido desde los carros dentro", async ({ page }) => {
  await setTariff(page);
  const number = fresh("L");
  const booth = await enter(page, number);
  await booth.getByText("Dentro", { exact: true }).click();
  const row = booth.getByRole("listitem").filter({ hasText: number });
  await expect(row).toContainText("debe $30.00");
  await row.getByRole("button", { name: "Perdió su boleto" }).click();
  await expect(page).toHaveURL(/\/comercio\/cobrar\/[0-9a-f-]{36}/);
  await expect(page.getByText("$230.00", { exact: true })).toBeVisible();
});

test("el pensionado paga su mes y el dueño lo ve al corriente", async ({ page, browser }) => {
  const number = fresh("P");
  const settings = await openMerchantScreen(page, "estacionamiento");
  await settings.getByLabel("Número", { exact: true }).fill(number);
  await settings.getByLabel("Cuota al mes, en pesos").fill("1200");
  await settings.getByRole("button", { name: "Dar de alta" }).click();
  const row = settings.getByRole("listitem").filter({ hasText: number });
  await expect(row).toContainText("$1,200.00 al mes · sin pagos todavía");

  const driver = await (await browser.newContext()).newPage();
  const screen = await openCustomerScreen(driver, "estacionamiento");
  await screen.getByText("Pensión", { exact: true }).click();
  await screen.getByLabel("Número de tu pensión").fill(number);
  await screen.getByRole("button", { name: "Ver cuánto debo" }).click();
  await expect(screen.getByText(`Pensión ${number}: sin pagos todavía`)).toBeVisible();
  await screen.getByRole("button", { name: "Pagar un mes: $1,200.00" }).click();
  await pay(driver);

  await expect(async () => {
    await page.reload();
    const owner = page.frameLocator("iframe");
    await expect(owner.getByRole("listitem").filter({ hasText: number })).toContainText(
      "al corriente, pagada hasta el",
      {
        timeout: 1_000,
      },
    );
  }).toPass({ timeout: 15_000 });
});

test("las pantallas caben en celular, tablet y computadora", async ({ page }) => {
  await openMerchantScreen(page, "estacionamiento");
  await expectFits(page, "Carros dentro");
  await openCustomerScreen(page, "estacionamiento");
  await expectFits(page, "Número de tu boleto");
  await openTeamScreen(page, "estacionamiento");
  await expectFits(page, "Número del boleto que entra");
});
