import type { RecipeId } from "./types.ts";

export interface RecipeInputSpec {
  name: string;
  label: string;
  required: boolean;
}

export interface Recipe {
  id: RecipeId;
  label: string;
  description: string;
  inputs: RecipeInputSpec[];
  outputs: { name: string; label: string }[];
  /** Default waterfall: free sources first, then paid ones, cheapest first. */
  defaultProviders: string[];
  /** Answers below this (0-100) are only used if nothing better turns up. */
  minConfidence: number;
}

export const RECIPES: Record<RecipeId, Recipe> = {
  work_email: {
    id: "work_email",
    label: "Find work email",
    description: "Finds a person's work email from their name and company domain.",
    inputs: [
      { name: "first_name", label: "First name", required: true },
      { name: "last_name", label: "Last name", required: true },
      { name: "domain", label: "Company domain", required: true },
    ],
    outputs: [
      { name: "email", label: "Email" },
      { name: "email_status", label: "Email status" },
    ],
    // Pattern guessing is free but a guess, so it goes last as the fallback.
    defaultProviders: ["hunter", "apollo", "prospeo", "findymail", "leadmagic", "enrow", "dropcontact", "lusha", "pdl", "pattern"],
    minConfidence: 50,
  },
  person_profile: {
    id: "person_profile",
    label: "Enrich person",
    description: "Job title, LinkedIn URL and email for a person at a company.",
    inputs: [
      { name: "first_name", label: "First name", required: true },
      { name: "last_name", label: "Last name", required: true },
      { name: "domain", label: "Company domain", required: true },
      { name: "linkedin_url", label: "LinkedIn URL", required: false },
    ],
    outputs: [
      { name: "title", label: "Job title" },
      { name: "linkedin_url", label: "LinkedIn URL" },
      { name: "email", label: "Email" },
      { name: "company_name", label: "Company name" },
    ],
    defaultProviders: ["apollo", "pdl", "dropcontact"],
    minConfidence: 0,
  },
  company_profile: {
    id: "company_profile",
    label: "Enrich company",
    description: "Name, description, socials, size, revenue and funding for a company domain.",
    inputs: [{ name: "domain", label: "Company domain", required: true }],
    outputs: [
      { name: "name", label: "Company name" },
      { name: "description", label: "Description" },
      { name: "linkedin_url", label: "LinkedIn URL" },
      { name: "twitter_url", label: "X / Twitter URL" },
      { name: "contact_email", label: "Contact email" },
      { name: "industry", label: "Industry" },
      { name: "employee_count", label: "Employee count" },
      { name: "revenue", label: "Annual revenue" },
      { name: "founded_year", label: "Founded" },
      { name: "location", label: "Headquarters" },
      { name: "total_funding", label: "Total funding" },
      { name: "latest_funding_stage", label: "Latest funding round" },
      { name: "latest_funding_date", label: "Latest funding date" },
    ],
    defaultProviders: ["website", "apollo", "pdl"],
    minConfidence: 0,
  },
  verify_email: {
    id: "verify_email",
    label: "Verify email",
    description: "Checks whether an email address can receive mail.",
    inputs: [{ name: "email", label: "Email", required: true }],
    outputs: [
      { name: "status", label: "Status" },
      { name: "score", label: "Score" },
    ],
    defaultProviders: ["mx", "zerobounce", "neverbounce", "bouncer", "kickbox", "leadmagic", "hunter", "findymail", "dropcontact"],
    minConfidence: 50,
  },
  phone_number: {
    id: "phone_number",
    label: "Find phone number",
    description: "Finds a person's mobile or direct number from their LinkedIn profile.",
    inputs: [{ name: "linkedin_url", label: "LinkedIn URL", required: true }],
    outputs: [
      { name: "phone", label: "Phone" },
      { name: "phone_type", label: "Line type" },
    ],
    // Findymail and Prospeo are strongest in the US; Lusha and Dropcontact cover Europe.
    defaultProviders: ["findymail", "prospeo", "leadmagic", "lusha", "rocketreach", "datagma", "dropcontact"],
    minConfidence: 0,
  },
  tech_stack: {
    id: "tech_stack",
    label: "Detect tech stack",
    description: "The tools a company's website uses: analytics, CRM, chat, payments, hosting.",
    inputs: [{ name: "domain", label: "Company domain", required: true }],
    outputs: [{ name: "technologies", label: "Technologies" }],
    // The one paid-first waterfall: BuiltWith sees the whole site, the free scan only the homepage.
    // Without a BuiltWith key it is skipped and the free scan answers.
    defaultProviders: ["builtwith", "website", "apollo"],
    minConfidence: 0,
  },
  hashed_email: {
    id: "hashed_email",
    label: "Person from hashed email",
    description: "Who is behind an MD5 or SHA-256 email hash (from an ad platform, a CDP or a site pixel): name, title, company and work email.",
    inputs: [{ name: "email_hash", label: "Email hash", required: true }],
    outputs: [
      { name: "first_name", label: "First name" },
      { name: "last_name", label: "Last name" },
      { name: "email", label: "Work email" },
      { name: "title", label: "Job title" },
      { name: "company_name", label: "Company name" },
      { name: "company_domain", label: "Company domain" },
      { name: "linkedin_url", label: "LinkedIn URL" },
    ],
    // Only PDL and Apollo look people up by hash. The Go server runs it; see apps/server/internal/core/hashed.go.
    defaultProviders: ["pdl", "apollo"],
    minConfidence: 0,
  },
  uk_company: {
    id: "uk_company",
    label: "UK company record",
    description:
      "A UK company's entry in the Companies House register: company number, registered name, status, incorporation date, SIC codes, registered address and directors.",
    inputs: [
      { name: "company_name", label: "Company name", required: true },
      { name: "company_number", label: "Company number", required: false },
    ],
    outputs: [
      { name: "company_number", label: "Company number" },
      { name: "legal_name", label: "Registered name" },
      { name: "status", label: "Status" },
      { name: "incorporated_on", label: "Incorporated" },
      { name: "company_type", label: "Company type" },
      { name: "sic_codes", label: "SIC codes" },
      { name: "registered_address", label: "Registered address" },
      { name: "directors", label: "Directors" },
    ],
    // Only Companies House answers. The Go server runs it; see apps/server/internal/core/companieshouse.go.
    defaultProviders: ["companieshouse"],
    minConfidence: 0,
  },
};

export function recipeList(): Recipe[] {
  return Object.values(RECIPES);
}
