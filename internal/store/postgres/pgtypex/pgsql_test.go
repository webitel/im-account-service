package pgtypex

import "testing"

func TestCompactSQL(t *testing.T) {
	tests := []struct{ name, src, want string }{
		{
			name: "comments and spaces",
			src:  "SELECT a -- comment\n,  b /* multi\nline */ FROM t",
			want: "SELECT a,b FROM t",
		},
		{
			name: "literals as is",
			src:  "SELECT '--  not a comment' , \"Quoted  Name\"",
			want: "SELECT'--  not a comment',\"Quoted  Name\"",
		},
		{
			// pgx rewrites @arg to $N: WHEN$N would be an identifier
			name: "space before @named parameter after a word",
			src:  "CASE WHEN @voip::bool AND (w.c).id = (@c::x).id THEN w.s END\n WHERE id = @id AND d = @d",
			want: "CASE WHEN @voip::bool AND(w.c).id=(@c::x).id THEN w.s END WHERE id=@id AND d=@d",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := CompactSQL(tc.src); got != tc.want {
				t.Errorf("CompactSQL() =\n%q\nwant\n%q", got, tc.want)
			}
		})
	}
}
