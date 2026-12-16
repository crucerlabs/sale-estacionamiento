// Las capturas de tu README: corre make capturas. Siembra datos que se vean bien y toma solo el marco de tu módulo.
import { expect, type Page, test } from "@playwright/test";
import { openCustomerScreen, openMerchantScreen, openTeamScreen } from "./sale";

const capture = (page: Page, name: string) =>
  page.locator("iframe").screenshot({ path: `../capturas/${name}.png`, animations: "disabled" });
const suffix = String(Date.now()).slice(-3);

test("capturas de las pantallas para el README", async ({ page }) => {
  const booth = await openTeamScreen(page, "estacionamiento");
  for (const number of [`0${suffix}41`, `0${suffix}42`, `0${suffix}43`]) {
    await booth.getByLabel("Número del boleto que entra").fill(number);
    await booth.getByRole("button", { name: "Registrar entrada" }).click();
    await expect(booth.getByText(`Boleto ${number} entró a las`)).toBeVisible();
  }
  await capture(page, "equipo");

  const settings = await openMerchantScreen(page, "estacionamiento");
  await settings.getByLabel("Número", { exact: true }).fill(`P${suffix}`);
  await settings.getByLabel("Cuota al mes, en pesos").fill("1200");
  await settings.getByRole("button", { name: "Dar de alta" }).click();
  await expect(settings.getByText(`P${suffix} · $1,200.00 al mes`)).toBeVisible();
  await page.reload();
  await expect(page.frameLocator("iframe").getByText("Carros dentro")).toBeVisible();
  await capture(page, "comercio");

  const driver = await openCustomerScreen(page, "estacionamiento");
  await driver.getByLabel("Número de tu boleto").fill(`0${suffix}41`);
  await driver.getByRole("button", { name: "Ver cuánto debo" }).click();
  await expect(driver.getByRole("button", { name: /^Pagar / })).toBeVisible();
  await capture(page, "cliente");
});
