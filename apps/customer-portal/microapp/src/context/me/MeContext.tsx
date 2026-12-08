import { createContext } from "react";

export type MeContextType = {
  id: string;
  roles: string[];
  isAdmin: boolean;
  /** WSO2 staff, as opposed to a customer or partner. */
  isInternalUser: boolean;
  /** Staff outside the write groups; they cannot submit feedback. */
  isReadOnly: boolean;
  timezone?: string;
};

export const MeContext = createContext<MeContextType | null>(null);
