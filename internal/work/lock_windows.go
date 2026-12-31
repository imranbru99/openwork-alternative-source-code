package work

func hold(string) (func(), bool) { return func() {}, true }
