import { find, pensionStatus } from "./parking.js";
import { attempt, call, pesos, propose, ready } from "./ui/sale.js";

const form = find("#find");
const kind = () => form.elements.kind.value;
let found = null;

for (const input of form.elements.kind) {
  input.addEventListener("change", () => {
    find("#number-label").textContent =
      kind() === "ticket" ? "Número de tu boleto" : "Número de tu pensión";
    find("#result").hidden = true;
  });
}

function paidText(ticket) {
  if (ticket.exit_by_label) return `Ya pagaste. Sal antes de las ${ticket.exit_by_label}.`;
  if (ticket.paid_cents > 0) return "Ya pagaste. Puedes salir.";
  return "No debes nada: sigues en la tolerancia.";
}

function showTicket(ticket) {
  find("#detail").textContent =
    `Boleto ${ticket.number}: entraste a las ${ticket.entered_label} · ${ticket.stay_label}`;
  find("#total").textContent = pesos(ticket.due_cents);
  find("#settled").hidden = ticket.due_cents > 0;
  find("#settled").textContent = paidText(ticket);
  return ticket.due_cents;
}

function showPension(pension) {
  find("#detail").textContent = `Pensión ${pension.number}: ${pensionStatus(pension)}`;
  find("#total").textContent = `${pesos(pension.monthly_cents)} al mes`;
  find("#settled").hidden = true;
  return pension.monthly_cents;
}

async function look() {
  const path = kind() === "ticket" ? "tickets" : "pensions";
  const reply = await call(
    "GET",
    `${path}/${encodeURIComponent(form.elements.number.value.trim())}`,
  );
  found = { kind: kind(), number: reply.number };
  const due = kind() === "ticket" ? showTicket(reply) : showPension(reply);
  const pay = find("#pay");
  pay.hidden = due === 0;
  pay.textContent = kind() === "ticket" ? `Pagar ${pesos(due)}` : `Pagar un mes: ${pesos(due)}`;
  find("#result").hidden = false;
}

form.addEventListener("submit", (event) => {
  event.preventDefault();
  find("#result").hidden = true;
  attempt(look);
});
// El monto lo vuelve a calcular el servidor: aquí solo se dice qué se paga.
find("#pay").addEventListener("click", () => attempt(() => propose("proposals", found)));

ready();
