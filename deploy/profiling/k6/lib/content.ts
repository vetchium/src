import type { OpeningContent } from "typespec/common/openings";

const countries = ["SG", "DE", "US", "IN"];
const arrangements = ["on_site", "hybrid", "remote"];
const employmentTypes = ["full_time", "part_time", "contract", "internship"];
const titles = [
  "Platform engineer",
  "Support specialist",
  "Product designer",
  "Data analyst",
  "Operations lead",
  "Security engineer",
  "Researcher",
  "Account manager",
  "Service designer",
  "Technical writer",
];
const tagSets = [
  ["golang", "cloud-computing"],
  ["customer-support", "sales"],
  ["ui-ux-design", "product-management"],
  ["data-analytics", "sql", "python"],
  ["logistics", "supply-chain-management"],
];

export function openingContent(org: number, index: number): OpeningContent {
  const arrangement = arrangements[
    (index + org) % arrangements.length
  ] as string;
  const title = titles[index % titles.length] as string;
  return {
    title: `${title} ${index + 1}`,
    description: `## About the role\n\nProfiling Opening ${index + 1} of Org ${org + 1}.\n\n- Collaborate across regions\n- Share practical ideas`,
    language: "en",
    employing_country: countries[
      (index + 2 * org) % countries.length
    ] as string,
    work_arrangement: arrangement,
    employment_type: employmentTypes[
      (index + 2 * org) % employmentTypes.length
    ] as string,
    positions: (index % 3) + 1,
    tags: tagSets[(index + org) % tagSets.length] as string[],
    ...(arrangement === "remote"
      ? { remote_eligibility: { kind: "worldwide" } }
      : { location_details: "Flexible workspace near the city centre" }),
  };
}

// A one-page PDF whose offsets are exact, so the API accepts it as an offer
// letter. The text stays ASCII because k6 sends a string body as UTF-8.
export function offerLetterPDF(org: string, applicant: number): string {
  const text = `Offer of employment from ${org} to applicant ${applicant}`;
  const stream = `BT /F1 14 Tf 72 720 Td (${text}) Tj ET`;
  const objects = [
    "<< /Type /Catalog /Pages 2 0 R >>",
    "<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
    "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents 4 0 R /Resources << /Font << /F1 5 0 R >> >> >>",
    `<< /Length ${stream.length} >>\nstream\n${stream}\nendstream`,
    "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
  ];
  let out = "%PDF-1.4\n";
  const offsets: number[] = [];
  objects.forEach((object, index) => {
    offsets.push(out.length);
    out += `${index + 1} 0 obj\n${object}\nendobj\n`;
  });
  const xref = out.length;
  out += `xref\n0 ${objects.length + 1}\n0000000000 65535 f \n`;
  for (const offset of offsets) {
    out += `${String(offset).padStart(10, "0")} 00000 n \n`;
  }
  out += `trailer\n<< /Size ${objects.length + 1} /Root 1 0 R >>\nstartxref\n${xref}\n%%EOF\n`;
  return out;
}
