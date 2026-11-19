import { useEffect, useState } from "react";
import { ConfirmDialog } from "@/components/ui/ConfirmDialog";
import { Label } from "@/components/ui/label";
import { Input } from "@/components/ui/input";

/** A confirm dialog that also asks why (cancel and terminate). */
export function ReasonDialog({
  open,
  title,
  description,
  confirmLabel,
  tone = "danger",
  loading,
  onConfirm,
  onCancel,
}: {
  open: boolean;
  title: string;
  description: string;
  confirmLabel: string;
  tone?: "danger" | "neutral";
  loading?: boolean;
  onConfirm: (reason: string) => void;
  onCancel: () => void;
}) {
  const [reason, setReason] = useState("");
  useEffect(() => {
    if (open) setReason("");
  }, [open]);
  return (
    <ConfirmDialog
      open={open}
      title={title}
      description={description}
      confirmLabel={confirmLabel}
      tone={tone}
      loading={loading}
      onConfirm={() => onConfirm(reason.trim())}
      onCancel={onCancel}
    >
      <div className="space-y-1.5">
        <Label htmlFor="reason-input">Reason</Label>
        <Input
          id="reason-input"
          value={reason}
          onChange={(e) => setReason(e.target.value)}
          placeholder="Why? Shown in the run's history"
          disabled={loading}
        />
      </div>
    </ConfirmDialog>
  );
}
