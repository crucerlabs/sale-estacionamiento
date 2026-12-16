import { find, pensionStatus } from "./parking.js";
import { attempt, call, pesos, ready, toCents } from "./ui/sale.js";

const tariffForm = find("#tariff");
const fields = tariffForm.elements;

function item(text, ...controls) {
  const li = document.createElement("li");
  const span = document.createElement("span");
  span.textContent = text;
  li.append(span, ...controls);
  return li;
}

function button(text, action) {
  const b = document.createElement("button");
  b.type = "button";
  b.textContent = text;
  b.addEventListener("click", () => attempt(action));
  return b;
}

/** El marco de SALE no deja abrir confirm(): lo que no se deshace pide un segundo toque, por unos segundos. */
function twoTaps(text, confirmText, action) {
  const b = button(text, async () => {
    if (!b.dataset.armed) {
      b.dataset.armed = "1";
      b.textContent = confirmText;
      setTimeout(() => {
        delete b.dataset.armed;
        b.textContent = text;
      }, 5_000);
      return;
    }
    await action();
  });
  return b;
}

function insideItem(t) {
  return item(
    `${t.number} · entró ${t.entered_label} · ${t.stay_label} · debe ${pesos(t.due_cents)}`,
    twoTaps(`Cerrar ${t.number} sin cobrar`, `Confirmar: cerrar ${t.number}`, async () => {
      await call("POST", "settings/closes", { number: t.number });
      await loadDay();
    }),
  );
}

async function loadDay() {
  const { day, inside } = await call("GET", "settings/day");
  find("#entries").textContent = day.entries;
  find("#exits").textContent = day.exits;
  find("#inside-count").textContent = day.inside;
  find("#codi").textContent = pesos(day.codi_cents);
  find("#outside").textContent = pesos(day.outside_cents);
  find("#pensions-total").textContent = pesos(day.pensions_cents);
  find("#repeated").hidden = day.repeated_cents === 0;
  find("#repeated").textContent =
    `Hoy se pagó dos veces lo mismo por ${pesos(day.repeated_cents)}: devuélveselo a quien pagó de más.`;
  find("#booths").replaceChildren(
    ...(day.booths.length
      ? day.booths.map((b) =>
          item(
            `${b.name}: ${pesos(b.codi_cents)} con SALE · ${pesos(b.outside_cents)} fuera de SALE`,
          ),
        )
      : [item("Todavía no hay cobros hoy.")]),
  );
  find("#inside-list").replaceChildren(
    ...(inside.length ? inside.map(insideItem) : [item("No hay carros dentro.")]),
  );
}

async function loadTariff() {
  const { tariff, test_amount_cents: test } = await call("GET", "settings/tariff");
  fields.first_hour.value = tariff.first_hour_cents / 100;
  fields.fraction_minutes.value = tariff.fraction_minutes;
  fields.fraction.value = tariff.fraction_cents / 100;
  fields.grace_minutes.value = tariff.grace_minutes;
  fields.daily_cap.value = tariff.daily_cap_cents / 100;
  fields.lost_ticket.value = tariff.lost_ticket_cents / 100;
  fields.exit_minutes.value = tariff.exit_minutes;
  find("#test-amount").hidden = !test;
  find("#test-amount").textContent =
    `Tu cuenta es de prueba: cada cobro será de ${pesos(test)}, sin importar la tarifa.`;
  tariffForm.hidden = false;
}

async function saveTariff() {
  find("#saved").hidden = true;
  await call("PUT", "settings/tariff", {
    first_hour_cents: toCents(fields.first_hour.value),
    fraction_minutes: Number(fields.fraction_minutes.value),
    fraction_cents: toCents(fields.fraction.value),
    grace_minutes: Number(fields.grace_minutes.value),
    daily_cap_cents: toCents(fields.daily_cap.value),
    lost_ticket_cents: toCents(fields.lost_ticket.value),
    exit_minutes: Number(fields.exit_minutes.value),
  });
  find("#saved").hidden = false;
}

function pensionItem(p) {
  const fee = document.createElement("input");
  Object.assign(fee, {
    type: "number",
    inputMode: "decimal",
    min: "0.01",
    max: "10000",
    step: "0.01",
  });
  fee.value = p.monthly_cents / 100;
  fee.setAttribute("aria-label", `Cuota al mes de la pensión ${p.number}, en pesos`);
  return item(
    `${p.number} · ${pesos(p.monthly_cents)} al mes · ${pensionStatus(p)}`,
    fee,
    button(`Guardar cuota de ${p.number}`, async () => {
      await call("PUT", `settings/pensions/${p.id}`, { monthly_cents: toCents(fee.value) });
      await loadPensions();
    }),
    twoTaps(`Dar de baja ${p.number}`, `Confirmar baja de ${p.number}`, async () => {
      await call("DELETE", `settings/pensions/${p.id}`);
      await loadPensions();
    }),
  );
}

async function loadPensions() {
  const { pensions } = await call("GET", "settings/pensions");
  find("#pensions").replaceChildren(
    ...(pensions.length ? pensions.map(pensionItem) : [item("Todavía no tienes pensiones.")]),
  );
}

const addForm = find("#add-pension");
addForm.addEventListener("submit", (event) => {
  event.preventDefault();
  attempt(async () => {
    await call("POST", "settings/pensions", {
      number: addForm.elements.number.value,
      monthly_cents: toCents(addForm.elements.monthly.value),
    });
    addForm.reset();
    await loadPensions();
  });
});
tariffForm.addEventListener("submit", (event) => {
  event.preventDefault();
  attempt(saveTariff);
});
find("#reload").addEventListener("click", () => attempt(loadDay));

async function load() {
  find("#retry").hidden = false;
  await Promise.all([loadDay(), loadTariff(), loadPensions()]);
  find("#retry").hidden = true;
}
find("#retry").addEventListener("click", () => attempt(load));

await attempt(load);
ready();
