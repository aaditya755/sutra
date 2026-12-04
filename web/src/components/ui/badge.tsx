import * as React from "react";
import { cva, type VariantProps } from "class-variance-authority";
import { cn } from "@/lib/utils";

const badgeVariants = cva(
  "inline-flex items-center gap-1 whitespace-nowrap rounded-full border px-2 py-0.5 text-[11px] font-medium leading-4 transition-colors focus:outline-none [&_svg]:size-3",
  {
    variants: {
      variant: {
        default: "border-transparent bg-primary text-primary-foreground",
        secondary: "border-transparent bg-secondary text-secondary-foreground",
        outline: "text-foreground",
        // Soft, tinted status badges (readable on both light & dark cards):
        neutral: "border-transparent bg-muted text-muted-foreground",
        destructive: "border-transparent bg-destructive/12 text-destructive dark:bg-destructive/25",
        success: "border-transparent bg-success/15 text-success dark:bg-success/25",
        warning: "border-transparent bg-warning/15 text-warning dark:bg-warning/25",
        info: "border-transparent bg-info/12 text-info dark:bg-info/25",
        verified: "border-transparent bg-verified/15 text-verified dark:bg-verified/25",
        violet: "border-transparent bg-violet/12 text-violet dark:bg-violet/20",
        slate: "border-transparent bg-slate/15 text-slate dark:bg-slate/20",
        timedout: "border-destructive/55 bg-transparent text-destructive",
        thread: "border-transparent bg-thread/18 text-thread-strong dark:bg-thread/20 dark:text-thread",
      },
    },
    defaultVariants: {
      variant: "neutral",
    },
  },
);

export type BadgeVariant = NonNullable<VariantProps<typeof badgeVariants>["variant"]>;

/** Legacy color-name API (pass 1) kept for compatibility, mapped to variants. */
export type BadgeTone = "neutral" | "blue" | "teal" | "green" | "amber" | "red";
const TONE_TO_VARIANT: Record<BadgeTone, BadgeVariant> = {
  neutral: "neutral",
  blue: "info",
  teal: "verified",
  green: "success",
  amber: "warning",
  red: "destructive",
};

export interface BadgeProps
  extends React.HTMLAttributes<HTMLSpanElement>,
    VariantProps<typeof badgeVariants> {
  /** Legacy alias for `variant` using color names (neutral/blue/green/...). */
  tone?: BadgeTone;
  /** Pulse the badge to signal an in-flight/live state. */
  animated?: boolean;
}

function Badge({ className, variant, tone, animated, ...props }: BadgeProps) {
  const resolved = variant ?? (tone ? TONE_TO_VARIANT[tone] : undefined);
  return (
    <span
      className={cn(badgeVariants({ variant: resolved }), animated && "animate-pulse", className)}
      {...props}
    />
  );
}

export { Badge, badgeVariants };
