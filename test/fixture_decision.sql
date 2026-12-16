-- Isolated TEST only. Never include in the normal migration chain.
CREATE TABLE public.erl_test_user_decision (
 decision_id text PRIMARY KEY CHECK (decision_id ~ '^[0-9a-f]{64}$'),
 lease text NOT NULL CHECK (lease ~ '^[0-9a-f]{64}$'),
 principal uuid NOT NULL,
 action text NOT NULL CHECK (action IN ('seed','activate')),
 UNIQUE (principal, action)
);
REVOKE ALL ON public.erl_test_user_decision FROM PUBLIC;
