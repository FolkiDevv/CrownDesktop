/-
The penalty of package experience (estimate.go) and the search of package selector (policy.wave, policy.unlike), and
what ADR 0014 promises of them, proved over the rationals and lists. Lean 4 without libraries:

    lean Estimate.lean                                    # checks the proofs
    lean --run Estimate.lean > testdata/estimate.json     # the values TestPenaltyMatchesLean compares with the Go code

What is proved is the arithmetic and the order, not the state machine around them: its behaviour is what the simulator
tests of package selector are for.
-/

namespace Estimate

/-! ### The penalty -/

def forgiven : Rat := 1
def trustHours : Rat := 4
/-- Milliseconds. -/
def cost : Rat := 400
def maxPenalty : Rat := 2000

def excess (stalls : Rat) : Rat := max (stalls - forgiven) 0

/-- `rate`: the stalls per hour to expect. -/
def rate (stalls hours : Rat) : Rat := excess stalls / (hours + trustHours)

def penalty (stalls hours : Rat) : Rat := min (rate stalls hours * cost) maxPenalty

private theorem div_le_iff {a b c : Rat} (hb : 0 < b) : a / b ≤ c ↔ a ≤ c * b := by
  have := Rat.lt_div_iff (a := c) (b := a) hb
  grind

private theorem le_div_iff {a b c : Rat} (hb : 0 < b) : c ≤ a / b ↔ c * b ≤ a := by
  have := Rat.div_lt_iff (a := a) (c := c) hb
  grind

private theorem div_mul_self {a c : Rat} (hc : 0 < c) : a / c * c = a := by
  have := Rat.mul_inv_cancel c (by grind)
  rw [Rat.div_def]; grind

private theorem trust_pos {h : Rat} (hh : 0 ≤ h) : 0 < h + trustHours := by unfold trustHours; grind

private theorem excess_nonneg (s : Rat) : 0 ≤ excess s := by unfold excess; grind

theorem rate_nonneg {s h : Rat} (hh : 0 ≤ h) : 0 ≤ rate s h := by
  have := excess_nonneg s
  unfold rate
  rw [le_div_iff (trust_pos hh)]; grind

/-- One stall, or what is left of more, costs nothing: the server keeps the place its latency gives it. -/
theorem one_stall_is_forgiven {s h : Rat} (hs : s ≤ 1) : penalty s h = 0 := by
  have : excess s = 0 := by unfold excess forgiven; grind
  unfold penalty rate maxPenalty
  rw [this, Rat.div_def, Rat.zero_mul, Rat.zero_mul]
  grind

/-- Another stall never makes a server look better. -/
theorem stalls_hurt {s s' h : Rat} (hh : 0 ≤ h) (hs : s ≤ s') : rate s h ≤ rate s' h := by
  have hd := trust_pos hh
  unfold rate
  rw [div_le_iff hd, div_mul_self hd]
  unfold excess; grind

/-- Each stall adds at most 100 ms: no more than the default selector.Params.Tolerance, the lead a server needs to take
the traffic from one that works. So with that tolerance, or the 300 ms of the desktop, the second stall alone never sends
the traffic to a server that is not faster. A start asks for no lead: nothing works yet, and the order alone decides. -/
theorem each_stall {s h : Rat} (hh : 0 ≤ h) : rate (s + 1) h * cost ≤ rate s h * cost + 100 := by
  have hd := trust_pos hh
  have step : rate (s + 1) h ≤ rate s h + 1 / 4 := by
    have h1 := div_mul_self (a := excess s) hd
    unfold rate
    rw [div_le_iff hd, Rat.add_mul, h1]
    unfold excess forgiven trustHours
    grind
  unfold cost; grind

/-- Hours of traffic without a stall only speak for a server. -/
theorem work_helps {s h h' : Rat} (hh : 0 ≤ h) (le : h ≤ h') : rate s h' ≤ rate s h := by
  have h0 := rate_nonneg (s := s) hh
  have h1 := div_mul_self (a := excess s) (trust_pos hh)
  have h2 := Rat.mul_nonneg h0 (by grind : 0 ≤ h' - h)
  unfold rate at *
  rw [div_le_iff (trust_pos (by grind))]; grind

/-- A record that fades, both parts by the same factor, is forgiven: the rate never grows by waiting. -/
theorem forgiven_with_time {f s h : Rat} (hf : 0 ≤ f) (hf1 : f ≤ 1) (hh : 0 ≤ h) :
    rate (f * s) (f * h) ≤ rate s h := by
  have hfh := Rat.mul_nonneg hf hh
  have h0 := rate_nonneg (s := s) hh
  have h1 := div_mul_self (a := excess s) (trust_pos hh)
  have faded : excess (f * s) ≤ f * excess s := by
    have h3 : 0 ≤ f * excess s := Rat.mul_nonneg hf (excess_nonneg s)
    have h4 : 0 ≤ f * (excess s - (s - 1)) := Rat.mul_nonneg hf (by unfold excess forgiven; grind)
    generalize excess s = e at *
    unfold excess forgiven; grind
  have h2 : 0 ≤ rate s h * ((1 - f) * trustHours) :=
    Rat.mul_nonneg h0 (Rat.mul_nonneg (by grind) (by unfold trustHours; decide))
  have h5 : f * (rate s h * (h + trustHours)) = f * excess s := by unfold rate; rw [h1]
  generalize rate s h = r at *
  unfold rate
  rw [div_le_iff (trust_pos hfh)]; grind

theorem penalty_bounds {s h : Rat} (hh : 0 ≤ h) : 0 ≤ penalty s h ∧ penalty s h ≤ maxPenalty := by
  have : 0 ≤ rate s h * cost := Rat.mul_nonneg (rate_nonneg hh) (by unfold cost; decide)
  unfold penalty maxPenalty
  grind

/-- Moving for a lower score alone always gains more than the tolerance, so while the records stand such moves never come
back to where they were. -/
theorem moves_never_return (score : Nat → Rat) (tolerance : Rat) (ht : 0 ≤ tolerance)
    (step : ∀ n, score (n + 1) + tolerance < score n) : ∀ n, 0 < n → score n < score 0 := by
  intro n hn
  induction n with
  | zero => omega
  | succ k ih =>
    have := step k
    by_cases hk : 0 < k
    · have := ih hk; grind
    · have : k = 0 := by omega
      subst this; grind

/-! ### The search

`ranking` are the servers of a tier, best first, and `tried s` says that s was checked in this search. A wave takes the
first `n` not tried yet. The search with the traits checks more servers besides; wave for wave it is never behind the
search without them. This is of whole waves: when the slots for checks run out (selector.Params.MaxInFlight), a wave
starts in part, with or without the traits, and a server may be checked a wave later than it would be. -/

/-- s is in the next wave: not tried, with fewer than n such servers ahead of it. -/
def inWave (n : Nat) (ranking : List Nat) (tried : Nat → Bool) (s : Nat) : Prop :=
  s ∈ ranking ∧ tried s = false ∧ (ranking.takeWhile (· != s)).countP (fun x => !tried x) < n

/-- Whatever more was tried, a server the plain search checks in this wave is tried by now or in this wave too. -/
theorem wave_never_behind {n : Nat} {ranking : List Nat} {plain more : Nat → Bool}
    (ahead : ∀ s, plain s = true → more s = true) {s : Nat} (h : inWave n ranking plain s) :
    more s = true ∨ inWave n ranking more s := by
  by_cases hs : more s = true
  · exact Or.inl hs
  · refine Or.inr ⟨h.1, by simpa using hs, Nat.lt_of_le_of_lt ?_ h.2.2⟩
    apply List.countP_mono_left
    intro x _ hx
    cases hp : plain x with
    | false => rfl
    | true => simp [ahead x hp] at hx

/-- The servers tried after k waves, extra ones included. -/
def after (extra : Nat → Nat → Prop) (n : Nat) (ranking : List Nat) (tried : Nat → Nat → Bool) : Prop :=
  ∀ k s, tried (k + 1) s = true ↔ (tried k s = true ∨ inWave n ranking (tried k) s ∨ extra k s)

/-- Wave by wave, the search with the extra checks has tried every server the plain one has. -/
theorem search_never_behind {n : Nat} {ranking : List Nat} {extra : Nat → Nat → Prop} {plain more : Nat → Nat → Bool}
    (hp : after (fun _ _ => False) n ranking plain) (hm : after extra n ranking more)
    (start : ∀ s, plain 0 s = true → more 0 s = true) : ∀ k s, plain k s = true → more k s = true := by
  intro k
  induction k with
  | zero => exact start
  | succ k ih =>
    intro s hs
    rcases (hp k s).mp hs with h | h | h
    · exact (hm k s).mpr (Or.inl (ih s h))
    · rcases wave_never_behind ih h with h | h
      · exact (hm k s).mpr (Or.inl h)
      · exact (hm k s).mpr (Or.inr (Or.inl h))
    · exact h.elim

/-! ### The values for the Go test -/

def frac (r : Rat) : String := s!"\"{r.num}/{r.den}\""

def rows : List (List Rat) :=
  let stalls : List Rat := [0, 1 / 3, 1, 5 / 4, 2, 7 / 2, 9, 40, 500]
  let hours : List Rat := [0, 1 / 60, 1 / 2, 2, 5, 12, 31, 103, 200]
  let grid := stalls.flatMap fun s => hours.map fun h => (s, h)
  let faded := grid.map fun (s, h) => (s * (5 / 7), h * (5 / 7))
  (grid ++ faded).map fun (s, h) => [s, h, rate s h, penalty s h]

end Estimate

def main : IO Unit := do
  let lines := Estimate.rows.map fun row => "[" ++ ", ".intercalate (row.map Estimate.frac) ++ "]"
  IO.println ("[\n" ++ ",\n".intercalate lines ++ "\n]")
