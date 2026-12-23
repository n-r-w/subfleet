import { createContext } from 'react';

// A reconnect may invalidate still-mounted file grants without changing their source rows.
export const FileGrantEpoch = createContext(0);
