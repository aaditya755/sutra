import { walkthrough } from './walkthrough';

walkthrough('sutra-shipping', [
  ["Shipment requested", "The carrier receives a request with key parcel-1050.", "Simulate a lost response"],
  ["Response lost", "The carrier created label TRK-1050. The worker has no recorded result.", "Retry with the same key"],
  ["Label recovered", "The simulated carrier recognises parcel-1050 and returns TRK-1050. Two attempts produced one label because the carrier deduplicates requests."]
]);
