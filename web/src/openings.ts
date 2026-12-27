// Curated ECO opening database matched by longest UCI move prefix (zero runtime network calls).
export interface OpeningEntry {
  eco: string;
  name: string;
}

const OPENINGS: Record<string, OpeningEntry> = {
  // 1-move openings
  'e2e4': { eco: 'B00', name: "King's Pawn Game" },
  'd2d4': { eco: 'A40', name: "Queen's Pawn Game" },
  'c2c4': { eco: 'A10', name: 'English Opening' },
  'g1f3': { eco: 'A04', name: 'Réti Opening' },
  'f2f4': { eco: 'A02', name: "Bird's Opening" },
  'b2b3': { eco: 'A01', name: 'Nimzo-Larsen Attack' },
  'g2g3': { eco: 'A00', name: "King's Fianchetto Opening" },
  'b2b4': { eco: 'A00', name: 'Polish Opening' },
  'b1c3': { eco: 'A00', name: 'Van Geet Opening' },

  // King's Pawn: Open Games (1.e4 e5)
  'e2e4 e7e5': { eco: 'C20', name: 'Open Game' },
  'e2e4 e7e5 f2f4': { eco: 'C30', name: "King's Gambit" },
  'e2e4 e7e5 f2f4 e5f4': { eco: 'C33', name: "King's Gambit Accepted" },
  'e2e4 e7e5 f2f4 f8c5': { eco: 'C30', name: "King's Gambit Declined" },
  'e2e4 e7e5 b1c3': { eco: 'C25', name: 'Vienna Game' },
  'e2e4 e7e5 f1c4': { eco: 'C23', name: "Bishop's Opening" },
  'e2e4 e7e5 g1f3': { eco: 'C40', name: "King's Knight Opening" },
  'e2e4 e7e5 g1f3 g8f6': { eco: 'C42', name: 'Petrov Defense' },
  'e2e4 e7e5 g1f3 d7d6': { eco: 'C41', name: 'Philidor Defense' },
  'e2e4 e7e5 g1f3 b8c6': { eco: 'C44', name: 'Two Knights / Open Game' },
  'e2e4 e7e5 g1f3 b8c6 d2d4': { eco: 'C45', name: 'Scotch Game' },
  'e2e4 e7e5 g1f3 b8c6 d2d4 e5d4 f3d4': { eco: 'C45', name: 'Scotch Game: Classical' },
  'e2e4 e7e5 g1f3 b8c6 b1c3 g8f6': { eco: 'C47', name: 'Four Knights Game' },
  'e2e4 e7e5 g1f3 b8c6 f1c4': { eco: 'C50', name: 'Italian Game' },
  'e2e4 e7e5 g1f3 b8c6 f1c4 f8c5': { eco: 'C50', name: 'Giuoco Piano' },
  'e2e4 e7e5 g1f3 b8c6 f1c4 f8c5 c2c3': { eco: 'C53', name: 'Italian Game: Giuoco Piano' },
  'e2e4 e7e5 g1f3 b8c6 f1c4 f8c5 d2d3': { eco: 'C50', name: 'Italian Game: Giuoco Pianissimo' },
  'e2e4 e7e5 g1f3 b8c6 f1c4 g8f6': { eco: 'C55', name: 'Two Knights Defense' },
  'e2e4 e7e5 g1f3 b8c6 f1c4 g8f6 f3g5': { eco: 'C57', name: 'Fried Liver / Two Knights Attack' },
  'e2e4 e7e5 g1f3 b8c6 f1b5': { eco: 'C60', name: 'Ruy Lopez' },
  'e2e4 e7e5 g1f3 b8c6 f1b5 a7a6': { eco: 'C68', name: 'Ruy Lopez: Morphy Defense' },
  'e2e4 e7e5 g1f3 b8c6 f1b5 a7a6 b5c6': { eco: 'C68', name: 'Ruy Lopez: Exchange Variation' },
  'e2e4 e7e5 g1f3 b8c6 f1b5 a7a6 b5a4 g8f6': { eco: 'C78', name: 'Ruy Lopez: Morphy Defense' },
  'e2e4 e7e5 g1f3 b8c6 f1b5 a7a6 b5a4 g8f6 e1g1': { eco: 'C84', name: 'Ruy Lopez: Closed' },
  'e2e4 e7e5 g1f3 b8c6 f1b5 g8f6': { eco: 'C65', name: 'Ruy Lopez: Berlin Defense' },
  'e2e4 e7e5 g1f3 b8c6 f1b5 f7f5': { eco: 'C63', name: 'Ruy Lopez: Schliemann Defense' },

  // Sicilian Defense (1.e4 c5)
  'e2e4 c7c5': { eco: 'B20', name: 'Sicilian Defense' },
  'e2e4 c7c5 c2c3': { eco: 'B22', name: 'Sicilian Defense: Alapin Variation' },
  'e2e4 c7c5 b1c3': { eco: 'B23', name: 'Sicilian Defense: Closed' },
  'e2e4 c7c5 d2d4 c5d4 c2c3': { eco: 'B21', name: 'Smith-Morra Gambit' },
  'e2e4 c7c5 g1f3': { eco: 'B27', name: 'Sicilian Defense' },
  'e2e4 c7c5 g1f3 d7d6': { eco: 'B50', name: 'Sicilian Defense' },
  'e2e4 c7c5 g1f3 b8c6': { eco: 'B30', name: 'Sicilian Defense' },
  'e2e4 c7c5 g1f3 b8c6 f1b5': { eco: 'B30', name: 'Sicilian Defense: Rossolimo' },
  'e2e4 c7c5 g1f3 e7e6': { eco: 'B40', name: 'Sicilian Defense: French Variation' },
  'e2e4 c7c5 g1f3 d7d6 f1b5': { eco: 'B51', name: 'Sicilian Defense: Moscow Variation' },
  'e2e4 c7c5 g1f3 d7d6 d2d4 c5d4 f3d4 g8f6 b1c3': { eco: 'B56', name: 'Sicilian Defense: Open' },
  'e2e4 c7c5 g1f3 d7d6 d2d4 c5d4 f3d4 g8f6 b1c3 a7a6': { eco: 'B90', name: 'Sicilian Defense: Najdorf' },
  'e2e4 c7c5 g1f3 d7d6 d2d4 c5d4 f3d4 g8f6 b1c3 g7g6': { eco: 'B70', name: 'Sicilian Defense: Dragon' },
  'e2e4 c7c5 g1f3 d7d6 d2d4 c5d4 f3d4 g8f6 b1c3 b8c6': { eco: 'B56', name: 'Sicilian Defense: Classical' },
  'e2e4 c7c5 g1f3 d7d6 d2d4 c5d4 f3d4 g8f6 b1c3 e7e6': { eco: 'B80', name: 'Sicilian Defense: Scheveningen' },
  'e2e4 c7c5 g1f3 b8c6 d2d4 c5d4 f3d4 g7g6': { eco: 'B34', name: 'Sicilian Defense: Accelerated Dragon' },
  'e2e4 c7c5 g1f3 b8c6 d2d4 c5d4 f3d4 e7e5': { eco: 'B33', name: 'Sicilian Defense: Sveshnikov' },
  'e2e4 c7c5 g1f3 e7e6 d2d4 c5d4 f3d4 a7a6': { eco: 'B41', name: 'Sicilian Defense: Kan' },
  'e2e4 c7c5 g1f3 e7e6 d2d4 c5d4 f3d4 b8c6': { eco: 'B44', name: 'Sicilian Defense: Taimanov' },

  // Other responses to 1.e4
  'e2e4 e7e6': { eco: 'C00', name: 'French Defense' },
  'e2e4 e7e6 d2d4 d7d5': { eco: 'C00', name: 'French Defense' },
  'e2e4 e7e6 d2d4 d7d5 e4e5': { eco: 'C02', name: 'French Defense: Advance' },
  'e2e4 e7e6 d2d4 d7d5 e4d5': { eco: 'C01', name: 'French Defense: Exchange' },
  'e2e4 e7e6 d2d4 d7d5 b1c3': { eco: 'C10', name: 'French Defense: Classical' },
  'e2e4 e7e6 d2d4 d7d5 b1c3 f8b4': { eco: 'C15', name: 'French Defense: Winawer' },
  'e2e4 e7e6 d2d4 d7d5 b1d2': { eco: 'C03', name: 'French Defense: Tarrasch' },

  'e2e4 c7c6': { eco: 'B10', name: 'Caro-Kann Defense' },
  'e2e4 c7c6 d2d4 d7d5': { eco: 'B12', name: 'Caro-Kann Defense' },
  'e2e4 c7c6 d2d4 d7d5 e4e5': { eco: 'B12', name: 'Caro-Kann Defense: Advance' },
  'e2e4 c7c6 d2d4 d7d5 e4d5': { eco: 'B13', name: 'Caro-Kann Defense: Exchange' },
  'e2e4 c7c6 d2d4 d7d5 b1c3 d5e4 c3e4': { eco: 'B15', name: 'Caro-Kann Defense: Classical' },
  'e2e4 c7c6 d2d4 d7d5 b1c3 d5e4 c3e4 c8f5': { eco: 'B18', name: 'Caro-Kann Defense: Main Line' },
  'e2e4 c7c6 d2d4 d7d5 b1c3 d5e4 c3e4 b8d7': { eco: 'B17', name: 'Caro-Kann Defense: Karpov' },

  'e2e4 d7d5': { eco: 'B01', name: 'Scandinavian Defense' },
  'e2e4 d7d5 e4d5 d8d5': { eco: 'B01', name: 'Scandinavian Defense: Main Line' },
  'e2e4 d7d5 e4d5 g8f6': { eco: 'B01', name: 'Scandinavian Defense: Modern' },
  'e2e4 d7d6': { eco: 'B07', name: 'Pirc Defense' },
  'e2e4 g7g6': { eco: 'B06', name: 'Modern Defense' },
  'e2e4 g8f6': { eco: 'B02', name: "Alekhine's Defense" },

  // Queen's Pawn: 1.d4 d5
  'd2d4 d7d5': { eco: 'D00', name: "Queen's Pawn Game" },
  'd2d4 d7d5 g1f3 g8f6 c1f4': { eco: 'D02', name: 'London System' },
  'd2d4 d7d5 c1f4': { eco: 'D00', name: 'London System' },
  'd2d4 d7d5 c2c4': { eco: 'D06', name: "Queen's Gambit" },
  'd2d4 d7d5 c2c4 d5c4': { eco: 'D20', name: "Queen's Gambit Accepted" },
  'd2d4 d7d5 c2c4 e7e6': { eco: 'D30', name: "Queen's Gambit Declined" },
  'd2d4 d7d5 c2c4 c7c6': { eco: 'D10', name: 'Slav Defense' },
  'd2d4 d7d5 c2c4 c7c6 g1f3 g8f6 b1c3 e7e6': { eco: 'D43', name: 'Semi-Slav Defense' },
  'd2d4 d7d5 c2c4 c7c6 g1f3 g8f6 b1c3 d5c4': { eco: 'D15', name: 'Slav Defense: Main Line' },
  'd2d4 d7d5 c2c4 e7e6 b1c3 g8f6': { eco: 'D35', name: "Queen's Gambit Declined" },
  'd2d4 d7d5 c2c4 e7e6 b1c3 g8f6 c1g5': { eco: 'D50', name: "Queen's Gambit Declined" },
  'd2d4 d7d5 c2c4 e7e6 b1c3 c7c5': { eco: 'D32', name: 'Tarrasch Defense' },
  'd2d4 d7d5 c2c4 e7e5': { eco: 'D08', name: 'Albin Countergambit' },

  // Indian Defenses (1.d4 Nf6)
  'd2d4 g8f6': { eco: 'A45', name: 'Indian Game' },
  'd2d4 g8f6 c1f4': { eco: 'A45', name: 'London System' },
  'd2d4 g8f6 c2c4': { eco: 'A50', name: 'Indian Game' },
  'd2d4 g8f6 c2c4 g7g6': { eco: 'E60', name: "King's Indian Defense" },
  'd2d4 g8f6 c2c4 g7g6 b1c3 d7d5': { eco: 'D80', name: 'Grünfeld Defense' },
  'd2d4 g8f6 c2c4 g7g6 b1c3 f8g7': { eco: 'E60', name: "King's Indian Defense" },
  'd2d4 g8f6 c2c4 g7g6 b1c3 f8g7 e2e4 d7d6': { eco: 'E70', name: "King's Indian Defense" },
  'd2d4 g8f6 c2c4 e7e6': { eco: 'E00', name: 'Indian Game' },
  'd2d4 g8f6 c2c4 e7e6 b1c3 f8b4': { eco: 'E20', name: 'Nimzo-Indian Defense' },
  'd2d4 g8f6 c2c4 e7e6 g1f3 b7b6': { eco: 'E12', name: "Queen's Indian Defense" },
  'd2d4 g8f6 c2c4 e7e6 g1f3 f8b4': { eco: 'E11', name: 'Bogo-Indian Defense' },
  'd2d4 g8f6 c2c4 e7e6 g2g3': { eco: 'E01', name: 'Catalan Opening' },
  'd2d4 g8f6 c2c4 c7c5': { eco: 'A56', name: 'Benoni Defense' },
  'd2d4 g8f6 c2c4 c7c5 d4d5 b7b5': { eco: 'A57', name: 'Benko Gambit' },
  'd2d4 f7f5': { eco: 'A80', name: 'Dutch Defense' },

  // Flank openings
  'c2c4 e7e5': { eco: 'A20', name: 'English Opening: Reversed Sicilian' },
  'c2c4 c7c5': { eco: 'A30', name: 'English Opening: Symmetrical' },
  'c2c4 g8f6': { eco: 'A15', name: 'English Opening: Anglo-Indian' },
  'g1f3 d7d5': { eco: 'A06', name: 'Réti Opening' },
  'g1f3 d7d5 c2c4': { eco: 'A09', name: 'Réti Opening' },
  'g1f3 g8f6': { eco: 'A05', name: 'Réti Opening' },
  'g1f3 d7d5 g2g3': { eco: 'A07', name: "King's Indian Attack" },
};

export function detectOpening(uciMoves: string[]): OpeningEntry | null {
  if (uciMoves.length === 0) return null;
  const maxLen = Math.min(uciMoves.length, 10);
  for (let len = maxLen; len >= 1; len--) {
    const key = uciMoves.slice(0, len).join(' ');
    const found = OPENINGS[key];
    if (found) return found;
  }
  return null;
}
