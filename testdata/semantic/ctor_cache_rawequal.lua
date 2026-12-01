local function f()
    local prev
    local same=0
    local sum=0
    for i=1,3 do
        local rec={x=i,y=10}
        if prev and rawequal(prev,rec) then
            same=same+1
        end
        prev=rec
        sum=sum+rec.x+rec.y
        sum=sum+rec.x+rec.y
    end
    return sum,same
end
return f()
