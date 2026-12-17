// Local simulation only. Each step models one durable boundary in the example.
const lab = document.querySelector("[data-sutra-lab]");
if (lab) {
  const scenarios = {
    approval: [
      ["Charge recorded", "The journal contains receipt R-1050. The worker waits for approval.", "Stop worker"],
      ["Worker offline", "The workflow is still open. Sutra can accept a signal while no worker is polling.", "Send approval"],
      ["Approval saved", "PostgreSQL holds both the receipt and the signal. Shipping has not started.", "Start replacement worker"],
      ["Workflow replayed", "The replacement worker reads R-1050 and consumes the approval. The charge activity did not run again.", "Finish timer and ship"],
      ["Order shipped", "One charge and one shipment. The timer and shipment result are now in the journal."]
    ],
    retry: [
      ["Shipment requested", "The carrier receives a request with key parcel-1050.", "Simulate a lost response"],
      ["Response lost", "The carrier created label TRK-1050. The worker has no recorded result.", "Retry with the same key"],
      ["Label recovered", "The simulated carrier recognises parcel-1050 and returns TRK-1050. Two attempts produced one label because the carrier deduplicates requests."]
    ]
  };
  const select = lab.querySelector("select");
  const next = lab.querySelector("button");
  const status = lab.querySelector("[role=status]");
  let index = 0;
  function render() {
    const steps = scenarios[select.value];
    const [title, detail, action] = steps[index];
    const heading = document.createElement("strong");
    heading.textContent = (index + 1) + " / " + steps.length + "  ·  " + title;
    status.replaceChildren(heading, document.createTextNode(detail));
    next.textContent = action || "Run again";
  }
  select.addEventListener("change", () => { index = 0; render(); });
  next.addEventListener("click", () => {
    index = (index + 1) % scenarios[select.value].length;
    render();
  });
  render();
  lab.hidden = false;
}
