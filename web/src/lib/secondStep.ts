import { V2ProblemError } from "@/api/v2/request";
import type { components } from "@/api/v2/schema";

export type SecondStep = components["schemas"]["SecondFactorChallenge"];

/** What the server asks for after the password, when the refusal says so. */
export function secondStepOf(error: unknown): SecondStep | null {
  if (!(error instanceof V2ProblemError) || error.problemType !== "second_factor_required") {
    return null;
  }
  return error.problem.second_factor ?? null;
}
