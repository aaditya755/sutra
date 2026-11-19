import { useEffect, useState, type ReactNode } from "react";
import { Button } from "./button";
import { Input } from "./input";
import type { Action } from "../../feature/auth/permissions";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "./dialog";

export interface ConfirmDialogProps {
  open: boolean;
  title: string;
  description?: string;
  confirmLabel?: string;
  cancelLabel?: string;
  tone?: "danger" | "neutral";
  loading?: boolean;
  onConfirm: () => void;
  onCancel: () => void;
  /** When set, the confirm button stays disabled until this exact text is typed. */
  requireText?: string;
  /** Extra content shown between the description and the buttons. */
  children?: ReactNode;
  permission?: Action;
}

/**
 * Confirmation modal built on the accessible Radix Dialog (focus trap, escape,
 * scroll lock). Keeps the original imperative props so call sites are unchanged.
 */
export function ConfirmDialog({
  open,
  title,
  description,
  confirmLabel = "Confirm",
  cancelLabel = "Cancel",
  tone = "neutral",
  loading = false,
  onConfirm,
  onCancel,
  requireText,
  children,
  permission,
}: ConfirmDialogProps) {
  const [typed, setTyped] = useState("");
  // Start empty every time it opens, so an earlier answer never carries over.
  useEffect(() => {
    if (open) setTyped("");
  }, [open]);
  const typedOk = !requireText || typed === requireText;

  return (
    <Dialog open={open} onOpenChange={(next) => !next && !loading && onCancel()}>
      <DialogContent className="max-w-sm" hideClose>
        <DialogHeader>
          <DialogTitle>{title}</DialogTitle>
          {description && <DialogDescription>{description}</DialogDescription>}
        </DialogHeader>
        {children}
        {requireText ? (
          <div className="space-y-1.5">
            <label htmlFor="confirm-dialog-typed" className="text-sm">
              Type <span className="font-mono font-semibold">{requireText}</span> to confirm
            </label>
            <Input
              id="confirm-dialog-typed"
              value={typed}
              onChange={(e) => setTyped(e.target.value)}
              autoComplete="off"
              spellCheck={false}
              disabled={loading}
            />
          </div>
        ) : null}
        <DialogFooter>
          <Button variant="outline" onClick={onCancel} disabled={loading}>
            {cancelLabel}
          </Button>
          <Button
            permission={permission}
            variant={tone === "danger" ? "destructive" : "default"}
            onClick={onConfirm}
            loading={loading}
            disabled={!typedOk}
          >
            {confirmLabel}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
