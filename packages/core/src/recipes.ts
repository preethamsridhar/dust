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
    defaultProviders: ["hunter", "apollo", "pdl", "pattern"],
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
    defaultProviders: ["apollo", "pdl"],
    minConfidence: 0,
  },
  company_profile: {
    id: "company_profile",
    label: "Enrich company",
    description: "Name, description, socials and size for a company domain.",
    inputs: [{ name: "domain", label: "Company domain", required: true }],
    outputs: [
      { name: "name", label: "Company name" },
      { name: "description", label: "Description" },
      { name: "linkedin_url", label: "LinkedIn URL" },
      { name: "twitter_url", label: "X / Twitter URL" },
      { name: "contact_email", label: "Contact email" },
      { name: "industry", label: "Industry" },
      { name: "employee_count", label: "Employee count" },
    ],
    defaultProviders: ["website", "pdl"],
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
    defaultProviders: ["mx", "hunter"],
    minConfidence: 50,
  },
};

export function recipeList(): Recipe[] {
  return Object.values(RECIPES);
}
