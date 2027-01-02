import { Select, type SelectProps } from "antd";
import type {
  ModerationReasonCode,
  ModerationReasonGroup,
} from "typespec/common/moderation";
import { reasonsByGroup, reasonText } from "./reasons.ts";

export interface ReasonNames {
  /** Undefined for a code the portal has no name for. */
  code: (code: ModerationReasonCode) => string | undefined;
  group: (group: ModerationReasonGroup) => string;
}

export type ReasonCodeSelectProps = Omit<
  SelectProps<ModerationReasonCode>,
  "options"
> & {
  codes: readonly ModerationReasonCode[];
  names: ReasonNames;
};

/** The reason codes by group, searchable by code or name. */
export function ReasonCodeSelect({
  codes,
  names,
  ...props
}: ReasonCodeSelectProps) {
  return (
    <Select<ModerationReasonCode>
      popupMatchSelectWidth={false}
      showSearch={{ optionFilterProp: "label" }}
      {...props}
      options={reasonsByGroup(codes).map(({ group, codes }) => ({
        label: names.group(group),
        options: codes.map((code) => ({
          value: code,
          label: reasonText(code, names.code(code)),
        })),
      }))}
    />
  );
}
