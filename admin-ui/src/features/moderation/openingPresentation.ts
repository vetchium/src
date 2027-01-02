import type { OpeningPresentation } from "@vetchium/portal-ui/openings";
import type { TFunction } from "i18next";
import {
  type ApplicationQuestion,
  QuestionNumber,
} from "typespec/common/openings";

function displayName(names: Intl.DisplayNames, value: string): string {
  try {
    return names.of(value) ?? value;
  } catch {
    return value;
  }
}

function describeQuestion(
  t: TFunction,
  locale: string,
  question: ApplicationQuestion,
): string {
  const parts = [
    t(`moderation.opening.questionTypes.${question.type}`, {
      defaultValue: question.type,
    }),
    t(
      question.required
        ? "moderation.opening.required"
        : "moderation.opening.optional",
    ),
  ];
  if (question.type === QuestionNumber) {
    const format = new Intl.NumberFormat(locale).format;
    const { min, max } = question;
    if (min !== undefined && max !== undefined)
      parts.push(
        t("moderation.opening.range", { min: format(min), max: format(max) }),
      );
    else if (min !== undefined)
      parts.push(t("moderation.opening.atLeast", { min: format(min) }));
    else if (max !== undefined)
      parts.push(t("moderation.opening.atMost", { max: format(max) }));
  }
  if (question.options?.length)
    parts.push(
      t("moderation.opening.choices", {
        options: question.options.join(", "),
      }),
    );
  return parts.join(" · ");
}

/** The words of an Opening view in this portal. The admin API reads no tag
 * catalog, so a tag shows as its OID. */
export function openingPresentation(
  t: TFunction,
  locale: string,
): OpeningPresentation {
  const countries = new Intl.DisplayNames([locale], { type: "region" });
  const languages = new Intl.DisplayNames([locale], { type: "language" });
  const numbers = new Intl.NumberFormat(locale, { maximumFractionDigits: 0 });
  const word = (group: string, value: string) =>
    t(`moderation.opening.${group}.${value}`, { defaultValue: value });
  return {
    labels: {
      description: t("moderation.opening.description"),
      details: t("moderation.opening.details"),
      language: t("moderation.opening.language"),
      employingCountry: t("moderation.opening.country"),
      workArrangement: t("moderation.opening.workArrangement"),
      locationDetails: t("moderation.opening.locationDetails"),
      remoteEligibility: t("moderation.opening.remoteEligibility"),
      employmentType: t("moderation.opening.employmentType"),
      positions: t("moderation.opening.positions"),
      experienceYears: t("moderation.opening.experienceYears"),
      minimumEducation: t("moderation.opening.minimumEducation"),
      salary: t("moderation.opening.salary"),
      tags: t("moderation.opening.tags"),
    },
    formatters: {
      language: (value) => displayName(languages, value),
      country: (value) => displayName(countries, value),
      workArrangement: (value) => word("workArrangements", value),
      remoteEligibility: (kind, values) =>
        kind === "worldwide"
          ? t("moderation.opening.worldwide")
          : values.map((value) => displayName(countries, value)).join(", "),
      employmentType: (value) => word("employmentTypes", value),
      experienceYears: (min, max) =>
        min !== undefined && max !== undefined
          ? t("moderation.opening.experienceRange", { min, max })
          : min !== undefined
            ? t("moderation.opening.experienceMin", { min })
            : t("moderation.opening.experienceMax", { max }),
      minimumEducation: (value) => word("education", value),
      salary: (currency, min, max, period) =>
        `${currency} ${numbers.format(min)}–${numbers.format(max)} ${word("salaryPeriods", period)}`,
      tag: (oid) => oid,
    },
    questions: {
      heading: t("moderation.opening.questions"),
      summary: (total, required) =>
        t("moderation.opening.questionSummary", { count: total, required }),
      describe: (question) => describeQuestion(t, locale, question),
    },
  };
}
