"use client";

import { Radio as RadioPrimitive } from "@base-ui/react/radio";
import { RadioGroup as RadioGroupPrimitive } from "@base-ui/react/radio-group";
import * as React from "react";
import {
  type SegmentedControlSize,
  segmentedControlItemVariants,
  segmentedControlRootClassName,
} from "@/lib/segmented-control";
import { cn } from "@/lib/utils";

const SegmentedControlContext =
  React.createContext<SegmentedControlSize>("default");

export function SegmentedControl({
  size = "default",
  className,
  children,
  ...props
}: RadioGroupPrimitive.Props & {
  size?: SegmentedControlSize;
}): React.ReactElement {
  return (
    <RadioGroupPrimitive
      className={cn(segmentedControlRootClassName, className)}
      data-size={size}
      data-slot="segmented-control"
      {...props}
    >
      <SegmentedControlContext.Provider value={size}>
        {children}
      </SegmentedControlContext.Provider>
    </RadioGroupPrimitive>
  );
}

export function SegmentedControlItem({
  size,
  className,
  ...props
}: RadioPrimitive.Root.Props & {
  size?: SegmentedControlSize;
}): React.ReactElement {
  const contextSize = React.useContext(SegmentedControlContext);
  const resolvedSize = size ?? contextSize;

  return (
    <RadioPrimitive.Root
      className={cn(
        segmentedControlItemVariants({
          size: resolvedSize,
          state: "checked",
        }),
        className,
      )}
      data-size={resolvedSize}
      data-slot="segmented-control-item"
      {...props}
    />
  );
}

export { type SegmentedControlSize };
