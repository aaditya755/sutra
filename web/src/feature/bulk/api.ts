import { api, nsPath, toQuery } from "../../services/api";
import type {
  BulkItemsResponse,
  BulkOperation,
  BulkOperationsResponse,
  BulkPreviewRequest,
  BulkPreviewResponse,
  CreateBulkOperationRequest,
  CreateBulkOperationResponse,
} from "../../types/sutra.types";

const base = (ns: string, rest = "") => nsPath(ns, `/bulk-operations${rest}`);

export const bulkApi = {
  /** How many runs an operation would act on, and the first 20. Writes nothing. */
  preview: (ns: string, body: BulkPreviewRequest) => api.post<BulkPreviewResponse>(base(ns, "/preview"), body),
  create: (ns: string, body: CreateBulkOperationRequest) => api.post<CreateBulkOperationResponse>(base(ns), body),
  list: (ns: string, cursor?: string, limit = 50) => api.get<BulkOperationsResponse>(base(ns, toQuery({ cursor, limit }))),
  get: (ns: string, id: string) => api.get<BulkOperation>(base(ns, `/${encodeURIComponent(id)}`)),
  items: (ns: string, id: string, q: { status?: string; cursor?: string; limit?: number }) =>
    api.get<BulkItemsResponse>(base(ns, `/${encodeURIComponent(id)}/items${toQuery({ status: q.status, cursor: q.cursor, limit: q.limit })}`)),
  cancel: (ns: string, id: string) => api.post<BulkOperation>(base(ns, `/${encodeURIComponent(id)}/cancel`), {}),
};
