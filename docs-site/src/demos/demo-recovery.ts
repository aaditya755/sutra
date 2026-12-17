import { walkthrough } from './walkthrough';

walkthrough('sutra-recovery', [
  ["Charge recorded", "The journal contains receipt R-1050. The worker waits for approval.", "Stop worker"],
  ["Worker offline", "The workflow is still open. Sutra can accept a signal while no worker is polling.", "Send approval"],
  ["Approval saved", "PostgreSQL holds both the receipt and the signal. Shipping has not started.", "Start replacement worker"],
  ["Workflow replayed", "The replacement worker reads R-1050 and consumes the approval. The charge activity did not run again.", "Finish timer and ship"],
  ["Order shipped", "One charge and one shipment. The timer and shipment result are now in the journal."]
]);
