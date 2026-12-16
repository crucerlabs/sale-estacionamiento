// Lo que comparten las tres pantallas del estacionamiento.

export const find = (selector) => document.querySelector(selector);

const dateFormat = new Intl.DateTimeFormat("es-MX", {
  day: "numeric",
  month: "short",
  year: "numeric",
  timeZone: "UTC",
});

/** Cómo va una pensión. paid_through es el último día pagado, como 2027-01-15. */
export function pensionStatus(pension) {
  if (!pension.paid_through) return "sin pagos todavía";
  const day = dateFormat.format(new Date(`${pension.paid_through}T00:00:00Z`));
  return pension.current
    ? `al corriente, pagada hasta el ${day}`
    : `vencida: estaba pagada hasta el ${day}`;
}
